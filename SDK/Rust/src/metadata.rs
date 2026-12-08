use base64::Engine;
use base64::engine::general_purpose::STANDARD;
use serde::{Serialize, Serializer};

use crate::settings::Setting;

/// Which kinds of tracking a module provides.
#[derive(Clone, Copy, Debug, Default, PartialEq, Eq, Serialize)]
pub struct Support {
    pub eye: bool,
    pub expression: bool,
}

impl Support {
    /// Eye and expression tracking.
    pub const BOTH: Support = Support {
        eye: true,
        expression: true,
    };

    pub(crate) fn to_byte(self) -> u8 {
        u8::from(self.eye) | u8::from(self.expression) << 1
    }

    pub(crate) fn from_byte(b: u8) -> Self {
        Support {
            eye: b & 1 != 0,
            expression: b & 2 != 0,
        }
    }

    /// The kinds present in both.
    pub fn intersect(self, other: Support) -> Support {
        Support {
            eye: self.eye && other.eye,
            expression: self.expression && other.expression,
        }
    }
}

/// User facing information about a module, shown on the Modules page.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
#[serde(rename_all = "camelCase")]
pub struct Metadata {
    pub name: String,
    /// What the module provides, in one sentence.
    pub description: String,
    pub author: String,
    pub version: String,
    /// Home page of the module or of the software it needs.
    pub page_url: String,
    /// What the user must set up before activating the module.
    pub usage_instructions: String,
    /// PNG encoded images, e.g. `include_bytes!("icon.png").to_vec()`.
    #[serde(serialize_with = "base64_list")]
    pub icons: Vec<Vec<u8>>,
    /// Operating systems the module is for (`windows`, `linux`, `darwin`).
    /// Empty means all.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub platforms: Vec<String>,
    /// The values the user can change on the Modules page. For a driver
    /// they are shared by all of its modules.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub settings: Vec<Setting>,
}

fn base64_list<S: Serializer>(icons: &[Vec<u8>], s: S) -> Result<S::Ok, S::Error> {
    s.collect_seq(icons.iter().map(|i| STANDARD.encode(i)))
}

/// What a module and a driver have in common. `kind` tells which of the
/// two a program's `--info` describes.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Identity {
    /// `Some("driver")` for a driver program, `None` for a module. The SDK
    /// sets it.
    #[serde(skip_serializing_if = "Option::is_none")]
    pub kind: Option<String>,
    pub id: String,
    pub metadata: Metadata,
}

/// What `--info` prints for a module.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Description {
    #[serde(flatten)]
    pub identity: Identity,
    pub supported: Support,
}

/// A module inside a driver program, as the driver's `--info` lists it.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct DriverModule {
    #[serde(flatten)]
    pub module: Description,
    /// The driver can remove this module on its own: the host runs the
    /// driver with `--remove=<id>`. See [`crate::Module::removable`].
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub removable: bool,
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::Driver;

    #[test]
    fn descriptions_are_flat() {
        let module = Description {
            identity: Identity {
                kind: None,
                id: "m".to_owned(),
                metadata: Metadata::default(),
            },
            supported: Support::BOTH,
        };
        let json = serde_json::to_value(&module).unwrap();
        assert_eq!(json["id"], "m");
        assert_eq!(json["supported"]["eye"], true);
        assert!(json.get("kind").is_none() && json.get("identity").is_none());

        let mut driver = Driver::new("d", Metadata::default())
            .installable(true)
            .module_suffix(&[".zip"]);
        driver.identity.kind = Some("driver".to_owned());
        driver.modules = vec![
            DriverModule {
                module: module.clone(),
                removable: true,
            },
            DriverModule {
                module,
                removable: false,
            },
        ];
        let json = serde_json::to_value(&driver).unwrap();
        assert_eq!(json["kind"], "driver");
        assert_eq!(json["id"], "d");
        assert_eq!(json["installable"], true);
        assert_eq!(json["moduleSuffix"][0], ".zip");
        assert_eq!(json["modules"][0]["id"], "m");
        assert_eq!(json["modules"][0]["removable"], true);
        assert!(json["modules"][1].get("removable").is_none());
        assert!(json["modules"][0].get("module").is_none());

        let fixed = serde_json::to_value(Driver::new("d", Metadata::default())).unwrap();
        assert!(fixed.get("installable").is_none() && fixed.get("modules").is_none());
        assert!(fixed.get("moduleSuffix").is_none());
    }
}
