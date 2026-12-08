use std::future::Future;
use std::path::Path;
use std::pin::Pin;

use serde::Serialize;

use crate::log::Logger;
use crate::metadata::{DriverModule, Identity, Metadata, Support};
use crate::serve::{describe, print_description, run_host};
use crate::settings::{Args, SettingValues};
use crate::tracking::TrackingData;
use crate::{Module, Result};

/// Static information of a driver program: one program that bundles
/// several modules. The host lists the driver separately and never loads
/// it; it loads the modules inside it instead.
#[derive(Clone, Debug, Default, PartialEq, Serialize)]
pub struct Driver {
    #[serde(flatten)]
    pub identity: Identity,
    /// Modules can be added to the driver: the host runs it with
    /// `--install=<path>`. Needs [`DriverOps::install`].
    #[serde(skip_serializing_if = "std::ops::Not::not")]
    pub installable: bool,
    /// The file name suffixes of the modules an installable driver takes,
    /// such as `".zip"`. The host only offers and passes files ending in
    /// one of them; without any it passes whatever file the user picks.
    #[serde(rename = "moduleSuffix", skip_serializing_if = "Vec::is_empty")]
    pub module_suffix: Vec<String>,
    /// The modules the driver contains. [`serve_driver`] fills them in.
    #[serde(skip_serializing_if = "Vec::is_empty")]
    pub modules: Vec<DriverModule>,
}

impl Driver {
    pub fn new(id: impl Into<String>, metadata: Metadata) -> Self {
        Driver {
            identity: Identity {
                kind: None,
                id: id.into(),
                metadata,
            },
            ..Default::default()
        }
    }

    /// Says whether modules can be added to the driver.
    pub fn installable(mut self, installable: bool) -> Self {
        self.installable = installable;
        self
    }

    /// Names the file name suffixes of the modules the driver takes.
    pub fn module_suffix(mut self, suffixes: &[&str]) -> Self {
        self.module_suffix = suffixes.iter().map(|s| (*s).to_owned()).collect();
        self
    }

    /// Whether the file may be passed to `--install`.
    fn takes_module(&self, path: &str) -> bool {
        let path = path.to_lowercase();
        self.module_suffix.is_empty()
            || self
                .module_suffix
                .iter()
                .any(|s| path.ends_with(&s.to_lowercase()))
    }
}

/// What a driver program does besides serving its modules.
#[derive(Default)]
pub struct DriverOps {
    /// Adds the module at the path to the driver (`--install`). Needed by a
    /// driver that is [`Driver::installable`].
    pub install: Option<Box<dyn FnOnce(&Path) -> Result<()>>>,
    /// Takes the module with the ID out of the driver (`--remove`). Needed
    /// when a module is [`Module::removable`].
    pub remove: Option<Box<dyn FnOnce(&str) -> Result<()>>>,
}

/// Runs a driver program for `modules` and exits the process.
///
/// - `--info` prints the driver and all of its modules as JSON.
/// - `--vfgmod=true --source=<id>` (set by the host) serves module `<id>`.
///   With `--driver-settings=<json>` (passed when the driver declares
///   settings) the values go to [`Module::configure_driver`], and with
///   `--settings=<json>` the module's own go to [`Module::configure`].
/// - Anything else refuses to run.
///
/// Wrap each module with [`BoxModule::new`]. It creates its own tokio
/// runtime; call it from a plain `fn main`.
pub fn serve_driver(driver: Driver, modules: Vec<BoxModule>) -> ! {
    serve_driver_with(driver, DriverOps::default(), modules)
}

/// [`serve_driver`] for a driver whose modules the host can change:
///
/// - `--install=<path>` calls [`DriverOps::install`] if the driver is
///   [`Driver::installable`].
/// - `--remove=<id>` calls [`DriverOps::remove`] for a module that is
///   [`Module::removable`].
///
/// Both exit when they are done, with the error on stderr if they fail.
pub fn serve_driver_with(mut driver: Driver, ops: DriverOps, modules: Vec<BoxModule>) -> ! {
    let Some(args) = Args::parse(std::env::args().skip(1), true) else {
        eprintln!(
            "{} is a VRCFaceTrackingGO driver. Install it from the Modules page instead of running it.",
            driver.identity.metadata.name
        );
        std::process::exit(2)
    };
    driver.identity.kind = Some("driver".to_owned());
    driver.modules = modules.iter().map(BoxModule::description).collect();
    if args.info {
        print_description(&driver);
    }
    if args.install.is_some() || args.remove.is_some() {
        match change(&driver, ops, args.install.as_deref(), args.remove.as_deref()) {
            Ok(()) => std::process::exit(0),
            Err(e) => {
                eprintln!("{e}");
                std::process::exit(1)
            }
        }
    }
    let id = driver.identity.id;
    match pick(modules, &args.source) {
        Ok(mut module) => {
            let logger = Logger::new(id.as_str());
            module.configure_driver(&SettingValues::resolve_or_default(
                &driver.identity.metadata.settings,
                args.driver_settings.as_deref(),
                &logger,
            ));
            module.configure(&SettingValues::resolve_or_default(
                &module.metadata().settings,
                args.settings.as_deref(),
                &logger,
            ));
            run_host(module, &id)
        }
        Err(e) => {
            eprintln!("{e}");
            std::process::exit(2)
        }
    }
}

/// Runs the `--install` or `--remove` a driver program was started with.
fn change(
    driver: &Driver,
    ops: DriverOps,
    install: Option<&str>,
    remove: Option<&str>,
) -> Result<()> {
    let id = &driver.identity.id;
    if let Some(path) = install {
        if driver.installable && !driver.takes_module(path) {
            let suffixes = driver.module_suffix.join(", ");
            return Err(format!("driver {id} installs {suffixes} files").into());
        }
        return match ops.install.filter(|_| driver.installable) {
            Some(run) => run(Path::new(path)),
            None => Err(format!("driver {id} cannot install modules").into()),
        };
    }
    let remove = remove.unwrap_or_default();
    let Some(module) = driver.modules.iter().find(|m| m.module.identity.id == remove) else {
        return Err(format!("this driver contains no module {remove:?}").into());
    };
    match ops.remove.filter(|_| module.removable) {
        Some(run) => run(remove),
        None => Err(format!("module {remove} cannot be removed from driver {id}").into()),
    }
}

/// Returns the module of `modules` with the given ID.
fn pick(mut modules: Vec<BoxModule>, source: &str) -> Result<BoxModule> {
    if source.is_empty() {
        return Err("no module selected: use --source".into());
    }
    match modules.iter().position(|m| m.id() == source) {
        Some(i) => Ok(modules.swap_remove(i)),
        None => Err(format!("this driver contains no module {source:?}").into()),
    }
}

type BoxFuture<'a, T> = Pin<Box<dyn Future<Output = T> + Send + 'a>>;

/// Object safe form of [`Module`].
trait DynModule: Send {
    fn dyn_id(&self) -> &str;
    fn dyn_metadata(&self) -> Metadata;
    fn dyn_supported(&self) -> Support;
    fn dyn_removable(&self) -> bool;
    fn dyn_configure(&mut self, settings: &SettingValues);
    fn dyn_configure_driver(&mut self, settings: &SettingValues);
    fn dyn_initialize<'a>(
        &'a mut self,
        logger: &'a Logger,
        avail: Support,
    ) -> BoxFuture<'a, Result<Support>>;
    fn dyn_update<'a>(&'a mut self, data: &'a mut TrackingData) -> BoxFuture<'a, Result<()>>;
    fn dyn_teardown(&mut self) -> BoxFuture<'_, Result<()>>;
}

impl<M: Module> DynModule for M {
    fn dyn_id(&self) -> &str {
        Module::id(self)
    }
    fn dyn_metadata(&self) -> Metadata {
        Module::metadata(self)
    }
    fn dyn_supported(&self) -> Support {
        Module::supported(self)
    }
    fn dyn_removable(&self) -> bool {
        Module::removable(self)
    }
    fn dyn_configure(&mut self, settings: &SettingValues) {
        Module::configure(self, settings)
    }
    fn dyn_configure_driver(&mut self, settings: &SettingValues) {
        Module::configure_driver(self, settings)
    }
    fn dyn_initialize<'a>(
        &'a mut self,
        logger: &'a Logger,
        avail: Support,
    ) -> BoxFuture<'a, Result<Support>> {
        Box::pin(Module::initialize(self, logger, avail))
    }
    fn dyn_update<'a>(&'a mut self, data: &'a mut TrackingData) -> BoxFuture<'a, Result<()>> {
        Box::pin(Module::update(self, data))
    }
    fn dyn_teardown(&mut self) -> BoxFuture<'_, Result<()>> {
        Box::pin(Module::teardown(self))
    }
}

/// A module of any type, so modules of different types can be passed to
/// [`serve_driver`] together.
pub struct BoxModule(Box<dyn DynModule>);

impl BoxModule {
    pub fn new<M: Module + 'static>(module: M) -> Self {
        BoxModule(Box::new(module))
    }

    fn description(&self) -> DriverModule {
        DriverModule {
            module: describe(self),
            removable: self.removable(),
        }
    }
}

impl Module for BoxModule {
    fn id(&self) -> &str {
        self.0.dyn_id()
    }
    fn metadata(&self) -> Metadata {
        self.0.dyn_metadata()
    }
    fn supported(&self) -> Support {
        self.0.dyn_supported()
    }
    fn removable(&self) -> bool {
        self.0.dyn_removable()
    }
    fn configure(&mut self, settings: &SettingValues) {
        self.0.dyn_configure(settings)
    }
    fn configure_driver(&mut self, settings: &SettingValues) {
        self.0.dyn_configure_driver(settings)
    }
    async fn initialize(&mut self, logger: &Logger, avail: Support) -> Result<Support> {
        self.0.dyn_initialize(logger, avail).await
    }
    async fn update(&mut self, data: &mut TrackingData) -> Result<()> {
        self.0.dyn_update(data).await
    }
    async fn teardown(&mut self) -> Result<()> {
        self.0.dyn_teardown().await
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(Default)]
    struct Fake {
        id: &'static str,
        removable: bool,
        speed: f64,
        port: i64,
    }

    impl Module for Fake {
        fn id(&self) -> &str {
            self.id
        }
        fn metadata(&self) -> Metadata {
            Metadata::default()
        }
        fn supported(&self) -> Support {
            Support::BOTH
        }
        fn removable(&self) -> bool {
            self.removable
        }
        fn configure(&mut self, settings: &SettingValues) {
            self.port = settings.int("port");
        }
        fn configure_driver(&mut self, settings: &SettingValues) {
            self.speed = settings.float("speed");
        }
        async fn initialize(&mut self, _: &Logger, avail: Support) -> Result<Support> {
            // Lets the test see what the boxed module was configured with.
            Err(format!("{} {} {:?}", self.port, self.speed, avail.eye).into())
        }
        async fn update(&mut self, _: &mut TrackingData) -> Result<()> {
            Ok(())
        }
        async fn teardown(&mut self) -> Result<()> {
            Ok(())
        }
    }

    #[test]
    fn pick_selects_one_module() {
        let modules = || {
            vec![
                BoxModule::new(Fake {
                    id: "eye",
                    ..Default::default()
                }),
                BoxModule::new(Fake {
                    id: "face",
                    ..Default::default()
                }),
            ]
        };
        assert!(pick(modules(), "").is_err());
        assert!(pick(modules(), "missing").is_err());
        assert_eq!(pick(modules(), "face").unwrap().id(), "face");
    }

    #[test]
    fn change_needs_the_flag_and_the_operation() {
        use std::cell::RefCell;
        use std::rc::Rc;

        let modules = [
            BoxModule::new(Fake {
                id: "gone",
                removable: true,
                ..Default::default()
            }),
            BoxModule::new(Fake {
                id: "stays",
                ..Default::default()
            }),
        ];
        let driver = |installable| {
            let mut d = Driver::new("d", Metadata::default()).installable(installable);
            d.modules = modules.iter().map(BoxModule::description).collect();
            d
        };
        let seen = Rc::new(RefCell::new(Vec::new()));
        let ops = || {
            let (a, b) = (seen.clone(), seen.clone());
            DriverOps {
                install: Some(Box::new(move |p| {
                    a.borrow_mut().push(format!("install {}", p.display()));
                    Ok(())
                })),
                remove: Some(Box::new(move |id| {
                    b.borrow_mut().push(format!("remove {id}"));
                    Ok(())
                })),
            }
        };
        assert!(driver(true).modules[0].removable && !driver(true).modules[1].removable);

        assert!(change(&driver(false), ops(), Some("/x"), None).is_err());
        assert!(change(&driver(true), DriverOps::default(), Some("/x"), None).is_err());
        assert!(change(&driver(true), ops(), None, Some("stays")).is_err());
        assert!(change(&driver(true), ops(), None, Some("missing")).is_err());
        assert!(change(&driver(true), DriverOps::default(), None, Some("gone")).is_err());
        assert!(seen.borrow().is_empty());

        change(&driver(true), ops(), Some("/x"), None).unwrap();
        change(&driver(false), ops(), None, Some("gone")).unwrap();
        assert_eq!(*seen.borrow(), ["install /x", "remove gone"]);

        // With suffixes named, only such files are installed.
        let zips = || driver(true).module_suffix(&[".zip"]);
        assert!(change(&zips(), ops(), Some("/x.txt"), None).is_err());
        change(&zips(), ops(), Some("/X.ZIP"), None).unwrap();
        assert_eq!(seen.borrow().len(), 3);
    }

    #[tokio::test]
    async fn boxed_module_is_configured() {
        use crate::Setting;
        let mut module = BoxModule::new(Fake {
            id: "eye",
            ..Default::default()
        });
        let defs = [Setting::float("speed", 1.0), Setting::int("port", 7)];
        module.configure_driver(&SettingValues::resolve(&defs, Some(r#"{"speed":2.5}"#)).unwrap());
        module.configure(&SettingValues::resolve(&defs, None).unwrap());
        let err = module
            .initialize(&Logger::new("test"), Support::BOTH)
            .await
            .unwrap_err();
        assert_eq!(err.to_string(), "7 2.5 true");
    }
}
