use std::collections::BTreeMap;

use serde::Serialize;
use serde_json::Value;

use crate::log::Logger;

/// The value of one setting.
#[derive(Clone, Debug, PartialEq, Serialize)]
#[serde(untagged)]
pub enum SettingValue {
    Bool(bool),
    Int(i64),
    Float(f64),
    Str(String),
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "lowercase")]
enum SettingType {
    Bool,
    Int,
    Float,
    String,
    Enum,
}

/// One value the user can change on the Modules page. List the settings of
/// a module in [`Metadata::settings`](crate::Metadata::settings); the host
/// shows a form for them, stores what the user enters and hands every value
/// to the module when it loads it (see
/// [`Module::configure`](crate::Module::configure)). The module keeps no
/// settings file of its own.
///
/// ```
/// # use vrcftgo_sdk::Setting;
/// let port = Setting::int("port", 8888)
///     .range(1.0, 65535.0)
///     .label("en", "Port")
///     .label("ja", "ポート");
/// ```
#[derive(Clone, Debug, PartialEq, Serialize)]
pub struct Setting {
    key: String,
    #[serde(rename = "type")]
    kind: SettingType,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    label: BTreeMap<String, String>,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    description: BTreeMap<String, String>,
    default: SettingValue,
    #[serde(skip_serializing_if = "Option::is_none")]
    min: Option<f64>,
    #[serde(skip_serializing_if = "Option::is_none")]
    max: Option<f64>,
    #[serde(skip_serializing_if = "Vec::is_empty")]
    options: Vec<SettingOption>,
}

#[derive(Clone, Debug, PartialEq, Serialize)]
struct SettingOption {
    value: String,
    #[serde(skip_serializing_if = "BTreeMap::is_empty")]
    label: BTreeMap<String, String>,
}

impl Setting {
    fn new(key: &str, kind: SettingType, default: SettingValue) -> Self {
        Setting {
            key: key.to_owned(),
            kind,
            label: BTreeMap::new(),
            description: BTreeMap::new(),
            default,
            min: None,
            max: None,
            options: Vec::new(),
        }
    }

    /// A switch. `key` names the value: it must be unique within the module,
    /// match `^[A-Za-z0-9][A-Za-z0-9._-]*$` and should never change, or the
    /// stored value is lost.
    pub fn bool(key: &str, default: bool) -> Self {
        Self::new(key, SettingType::Bool, SettingValue::Bool(default))
    }

    /// A whole number.
    pub fn int(key: &str, default: i64) -> Self {
        Self::new(key, SettingType::Int, SettingValue::Int(default))
    }

    /// A number.
    pub fn float(key: &str, default: f64) -> Self {
        Self::new(key, SettingType::Float, SettingValue::Float(default))
    }

    /// Free text.
    pub fn string(key: &str, default: &str) -> Self {
        Self::new(
            key,
            SettingType::String,
            SettingValue::Str(default.to_owned()),
        )
    }

    /// One of several choices, added with [`option`](Self::option). The
    /// value is a string; `default` must be the value of one of them.
    pub fn choice(key: &str, default: &str) -> Self {
        Self::new(
            key,
            SettingType::Enum,
            SettingValue::Str(default.to_owned()),
        )
    }

    /// Limits an int or float setting. The default must be within the
    /// limits.
    pub fn range(mut self, min: f64, max: f64) -> Self {
        self.min = Some(min);
        self.max = Some(max);
        self
    }

    /// Adds a choice to a [`choice`](Self::choice) setting. `labels` are
    /// its names by locale, e.g. `&[("en", "Fast"), ("ja", "速い")]`; the
    /// host falls back to `en` and then to `value`.
    pub fn option(mut self, value: &str, labels: &[(&str, &str)]) -> Self {
        self.options.push(SettingOption {
            value: value.to_owned(),
            label: labels
                .iter()
                .map(|(locale, text)| ((*locale).to_owned(), (*text).to_owned()))
                .collect(),
        });
        self
    }

    /// Sets the name shown to the user in `locale` (`en`, `ja`). The host
    /// falls back to `en` and then to the key.
    pub fn label(mut self, locale: &str, text: &str) -> Self {
        self.label.insert(locale.to_owned(), text.to_owned());
        self
    }

    /// Sets an explanation shown under the label in `locale`.
    pub fn description(mut self, locale: &str, text: &str) -> Self {
        self.description.insert(locale.to_owned(), text.to_owned());
        self
    }

    /// Returns `v` as a value of this setting, moved into range, or `None`
    /// if it does not fit.
    fn coerce(&self, v: &Value) -> Option<SettingValue> {
        match self.kind {
            SettingType::Bool => v.as_bool().map(SettingValue::Bool),
            SettingType::String => v.as_str().map(|s| SettingValue::Str(s.to_owned())),
            SettingType::Enum => v
                .as_str()
                .filter(|s| self.options.iter().any(|o| o.value == *s))
                .map(|s| SettingValue::Str(s.to_owned())),
            // 2^53: beyond it a JSON number no longer holds every integer.
            SettingType::Int => v
                .as_f64()
                .filter(|n| n.fract() == 0.0 && n.abs() <= 9_007_199_254_740_992.0)
                .map(|n| SettingValue::Int(self.clamp(n) as i64)),
            SettingType::Float => v
                .as_f64()
                .filter(|n| n.is_finite())
                .map(|n| SettingValue::Float(self.clamp(n))),
        }
    }

    fn clamp(&self, mut n: f64) -> f64 {
        let whole = self.kind == SettingType::Int;
        if let Some(min) = self.min {
            // A fractional limit must not produce a fractional int.
            n = n.max(if whole { min.ceil() } else { min });
        }
        if let Some(max) = self.max {
            n = n.min(if whole { max.floor() } else { max });
        }
        n
    }
}

/// The value of every declared setting, by key.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct SettingValues(BTreeMap<String, SettingValue>);

impl SettingValues {
    /// The value of every setting in `defs`: the one in the JSON object
    /// `raw` if it is valid, otherwise the default. Numbers outside the
    /// range are moved to the nearest limit. Without `raw` (an older host
    /// passes none) every setting has its default.
    pub fn resolve(defs: &[Setting], raw: Option<&str>) -> std::result::Result<Self, String> {
        let (given, err) = match raw.map(serde_json::from_str::<serde_json::Map<String, Value>>) {
            None => (serde_json::Map::new(), None),
            Some(Ok(map)) => (map, None),
            Some(Err(e)) => (serde_json::Map::new(), Some(e.to_string())),
        };
        let values = defs
            .iter()
            .map(|d| {
                let value = given
                    .get(&d.key)
                    .and_then(|v| d.coerce(v))
                    .unwrap_or_else(|| d.default.clone());
                (d.key.clone(), value)
            })
            .collect();
        match err {
            // The defaults are still usable; the caller decides what to do.
            Some(e) if !defs.is_empty() => Err(e),
            _ => Ok(SettingValues(values)),
        }
    }

    /// [`resolve`](Self::resolve), falling back to the defaults (and saying
    /// so in the log) when `raw` cannot be read.
    pub(crate) fn resolve_or_default(defs: &[Setting], raw: Option<&str>, logger: &Logger) -> Self {
        Self::resolve(defs, raw).unwrap_or_else(|e| {
            logger.warn(
                "Ignoring unreadable settings",
                serde_json::json!({"error": e}),
            );
            Self::resolve(defs, None).unwrap_or_default()
        })
    }

    /// The value of setting `key`, if it was declared.
    pub fn get(&self, key: &str) -> Option<&SettingValue> {
        self.0.get(key)
    }

    /// The bool setting `key`, or `false` if there is none.
    pub fn bool(&self, key: &str) -> bool {
        matches!(self.0.get(key), Some(SettingValue::Bool(true)))
    }

    /// The int setting `key`, or 0 if there is none.
    pub fn int(&self, key: &str) -> i64 {
        match self.0.get(key) {
            Some(SettingValue::Int(n)) => *n,
            _ => 0,
        }
    }

    /// The float setting `key`, or 0 if there is none.
    pub fn float(&self, key: &str) -> f64 {
        match self.0.get(key) {
            Some(SettingValue::Float(n)) => *n,
            Some(SettingValue::Int(n)) => *n as f64,
            _ => 0.0,
        }
    }

    /// The string or choice setting `key`, or `""` if there is none.
    pub fn str(&self, key: &str) -> &str {
        match self.0.get(key) {
            Some(SettingValue::Str(s)) => s,
            _ => "",
        }
    }
}

/// The host's command line.
#[derive(Debug, Default, PartialEq)]
pub(crate) struct Args {
    pub info: bool,
    pub host: bool,
    pub source: String,
    pub settings: Option<String>,
    pub driver_settings: Option<String>,
    /// The module a driver is to add to itself.
    pub install: Option<String>,
    /// The ID of the module a driver is to remove.
    pub remove: Option<String>,
}

impl Args {
    /// Parses the arguments after the program name. `None` means the
    /// program must refuse to run: an argument it does not know, or none of
    /// `--info`, `--vfgmod=true`, `--install` and `--remove`. `--source`,
    /// `--driver-settings`, `--install` and `--remove` are only known to a
    /// driver.
    pub(crate) fn parse(args: impl IntoIterator<Item = String>, driver: bool) -> Option<Args> {
        let mut out = Args::default();
        for arg in args {
            if arg == "--info" {
                out.info = true;
            } else if arg == "--vfgmod=true" {
                out.host = true;
            } else if let Some(v) = arg.strip_prefix("--settings=") {
                out.settings = Some(v.to_owned());
            } else if let Some(v) = arg.strip_prefix("--source=").filter(|_| driver) {
                out.source = v.to_owned();
            } else if let Some(v) = arg.strip_prefix("--install=").filter(|_| driver) {
                out.install = Some(v.to_owned());
            } else if let Some(v) = arg.strip_prefix("--remove=").filter(|_| driver) {
                out.remove = Some(v.to_owned());
            } else {
                // Anything else is not from the host.
                let v = arg.strip_prefix("--driver-settings=").filter(|_| driver)?;
                out.driver_settings = Some(v.to_owned());
            }
        }
        (out.info || out.host || out.install.is_some() || out.remove.is_some()).then_some(out)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn defs() -> Vec<Setting> {
        vec![
            Setting::bool("on", true),
            Setting::int("port", 8888).range(1.0, 65535.0),
            Setting::float("gain", 1.5).range(0.0, 2.0),
            Setting::string("host", "127.0.0.1"),
            Setting::choice("mode", "a")
                .option("a", &[])
                .option("b", &[("en", "B")]),
        ]
    }

    fn check(v: &SettingValues, on: bool, port: i64, gain: f64, host: &str, mode: &str) {
        assert_eq!(
            (
                v.bool("on"),
                v.int("port"),
                v.float("gain"),
                v.str("host"),
                v.str("mode")
            ),
            (on, port, gain, host, mode)
        );
    }

    #[test]
    fn resolve_uses_defaults_and_valid_values() {
        let d = defs();
        check(
            &SettingValues::resolve(&d, None).unwrap(),
            true,
            8888,
            1.5,
            "127.0.0.1",
            "a",
        );
        let v = SettingValues::resolve(
            &d,
            Some(r#"{"on":false,"port":9000,"gain":0.5,"host":"","mode":"b","extra":1}"#),
        )
        .unwrap();
        check(&v, false, 9000, 0.5, "", "b");
        assert!(v.get("extra").is_none());
    }

    #[test]
    fn resolve_repairs_invalid_values() {
        let d = defs();
        // Wrong types, a fractional int and an unknown choice fall back.
        let v = SettingValues::resolve(
            &d,
            Some(r#"{"on":"yes","port":80.5,"gain":true,"host":1,"mode":"c"}"#),
        )
        .unwrap();
        check(&v, true, 8888, 1.5, "127.0.0.1", "a");
        // Numbers are moved into range.
        let v = SettingValues::resolve(&d, Some(r#"{"port":0,"gain":9}"#)).unwrap();
        check(&v, true, 1, 2.0, "127.0.0.1", "a");
        // An int is a valid float.
        let v = SettingValues::resolve(&d, Some(r#"{"gain":1}"#)).unwrap();
        assert_eq!(v.float("gain"), 1.0);
        assert_eq!(v.float("port"), 8888.0);
    }

    #[test]
    fn unreadable_settings_fall_back_to_defaults() {
        let d = defs();
        assert!(SettingValues::resolve(&d, Some("{\"port\":")).is_err());
        assert!(SettingValues::resolve(&d, Some("[1]")).is_err());
        let v = SettingValues::resolve_or_default(&d, Some("{\"port\":"), &Logger::new("test"));
        check(&v, true, 8888, 1.5, "127.0.0.1", "a");
        // Nothing declared: nothing to complain about.
        assert_eq!(
            SettingValues::resolve(&[], Some("junk")),
            Ok(SettingValues::default())
        );
    }

    #[test]
    fn settings_serialize_like_the_go_sdk() {
        let s = Setting::int("port", 8888)
            .range(1.0, 65535.0)
            .label("en", "Port")
            .description("ja", "説明");
        assert_eq!(
            serde_json::to_value(&s).unwrap(),
            serde_json::json!({
                "key": "port", "type": "int", "label": {"en": "Port"},
                "description": {"ja": "説明"}, "default": 8888, "min": 1.0, "max": 65535.0
            })
        );
        let s = Setting::choice("mode", "a")
            .option("a", &[("en", "A")])
            .option("b", &[]);
        assert_eq!(
            serde_json::to_value(&s).unwrap(),
            serde_json::json!({
                "key": "mode", "type": "enum", "default": "a",
                "options": [{"value": "a", "label": {"en": "A"}}, {"value": "b"}]
            })
        );
        assert_eq!(
            serde_json::to_value(Setting::bool("on", true)).unwrap(),
            serde_json::json!({"key": "on", "type": "bool", "default": true})
        );
    }

    fn parse(args: &[&str], driver: bool) -> Option<Args> {
        Args::parse(args.iter().map(|a| (*a).to_owned()), driver)
    }

    #[test]
    fn parse_install_and_remove() {
        let a = parse(&["--install=/tmp/a module.zip"], true).unwrap();
        assert_eq!(a.install.as_deref(), Some("/tmp/a module.zip"));
        assert!(!a.info && !a.host && a.remove.is_none());
        let a = parse(&["--remove=eye"], true).unwrap();
        assert_eq!(a.remove.as_deref(), Some("eye"));
        // Only a driver knows them.
        assert_eq!(parse(&["--install=/tmp/a"], false), None);
        assert_eq!(parse(&["--remove=eye"], false), None);
    }

    #[test]
    fn parse_module_args() {
        assert!(parse(&["--info"], false).unwrap().info);
        let a = parse(&["--vfgmod=true"], false).unwrap();
        assert!(a.host && !a.info && a.settings.is_none());
        let a = parse(&["--vfgmod=true", r#"--settings={"a":1}"#], false).unwrap();
        assert_eq!(a.settings.as_deref(), Some(r#"{"a":1}"#));

        // Opened by accident, or by something that is not the host.
        assert_eq!(parse(&[], false), None);
        assert_eq!(parse(&["--settings={}"], false), None);
        assert_eq!(parse(&["--vfgmod=true", "--verbose"], false), None);
        assert_eq!(parse(&["--vfgmod=true", "file.txt"], false), None);
        // A module program is not a driver.
        assert_eq!(parse(&["--vfgmod=true", "--source=a"], false), None);
        assert_eq!(
            parse(&["--vfgmod=true", "--driver-settings={}"], false),
            None
        );
    }

    #[test]
    fn parse_driver_args() {
        let a = parse(
            &[
                "--vfgmod=true",
                "--source=eye",
                "--settings={}",
                r#"--driver-settings={"s":2}"#,
            ],
            true,
        )
        .unwrap();
        assert_eq!(a.source, "eye");
        assert_eq!(a.settings.as_deref(), Some("{}"));
        assert_eq!(a.driver_settings.as_deref(), Some(r#"{"s":2}"#));
        assert_eq!(parse(&["--source=eye"], true), None);
        assert_eq!(
            parse(&["--vfgmod=true", "--source=eye", "--other"], true),
            None
        );
    }
}
