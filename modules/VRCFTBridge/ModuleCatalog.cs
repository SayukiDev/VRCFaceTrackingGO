using System.IO.Compression;
using System.Reflection;
using System.Runtime.Loader;
using System.Text.Json;
using System.Text.RegularExpressions;
using Microsoft.Extensions.Logging;
using VRCFaceTracking;

namespace VRCFTBridge;

/// <summary>
/// The VRCFaceTracking modules bundled with the bridge: one folder per
/// module under modules/, laid out as VRCFaceTracking installs them.
/// </summary>
public sealed partial class ModuleCatalog(string dir, JsonLogger logger)
{
    /// <summary>The driver ID; module IDs are derived from module.json.</summary>
    public const string DriverId = "VRCFTBridge";

    private static readonly JsonSerializerOptions ReadOptions = new() { PropertyNameCaseInsensitive = true };
    private static readonly JsonSerializerOptions WriteOptions = new() { PropertyNamingPolicy = JsonNamingPolicy.CamelCase };

    /// <summary>The module.json VRCFaceTracking writes next to an installed module.</summary>
    private sealed class InstalledModule
    {
        public Guid ModuleId { get; set; }
        public string? Version { get; set; }
        public string? AuthorName { get; set; }
        public string? ModuleName { get; set; }
        public string? ModuleDescription { get; set; }
        public string? UsageInstructions { get; set; }
        public string? ModulePageUrl { get; set; }
        public string? DllFileName { get; set; }
    }

    private sealed record Entry(string Id, string DllPath, InstalledModule Info);

    // Metadata and Support as the host's --info JSON spells them.
    private sealed record Metadata(string Name, string Description, string Author, string Version,
        string PageUrl, string UsageInstructions, string[] Icons);
    private sealed record Support(bool Eye, bool Expression);
    // Every module can be removed again (--remove), and the bridge takes new
    // ones (--install).
    private sealed record Description(string Id, Metadata Metadata, Support Supported, bool Removable);
    private sealed record DriverDescription(string Kind, string Id, Metadata Metadata, bool Installable,
        string[] ModuleSuffix, Description[] Modules);

    /// <summary>The files the host offers for --install.</summary>
    private static readonly string[] ModuleSuffixes = [".zip", ".dll"];

    /// <summary>
    /// Returns the driver's --info JSON: the driver itself, described by
    /// metadata.json, and every bundled module that can be loaded.
    /// </summary>
    public string DescribeDriver(string metadataPath)
    {
        var md = JsonSerializer.Deserialize<JsonElement>(File.ReadAllText(metadataPath));
        string Get(string key) => md.TryGetProperty(key, out var v) ? v.GetString() ?? "" : "";
        var driver = new Metadata(Get("name"), Get("description"), Get("author"), Get("version"),
            Get("pageUrl"), Get("usageInstructions"), []);

        var modules = new List<Description>();
        foreach (var entry in Entries())
        {
            // Supported is only known from the module itself.
            var context = new ModuleLoadContext(entry.DllPath, collectible: true);
            try
            {
                var module = Instantiate(context, entry.DllPath);
                if (module == null) continue;
                var (eye, expression) = module.Supported;
                var info = entry.Info;
                modules.Add(new Description(entry.Id,
                    new Metadata(info.ModuleName ?? entry.Id, info.ModuleDescription ?? "", info.AuthorName ?? "",
                        info.Version ?? "", info.ModulePageUrl ?? "", info.UsageInstructions ?? "", []),
                    new Support(eye, expression), Removable: true));
            }
            catch (Exception e)
            {
                logger.LogWarning(e, "Skipping module {path}", entry.DllPath);
            }
            finally
            {
                context.Unload();
            }
        }
        return JsonSerializer.Serialize(
            new DriverDescription("driver", DriverId, driver, Installable: true, ModuleSuffixes, modules.ToArray()),
            WriteOptions);
    }

    /// <summary>
    /// Adds the module at <paramref name="path"/>: a module folder, a .zip
    /// of one, or a single module assembly. It replaces an installed
    /// module with the same folder name or the same ID.
    /// </summary>
    public void Install(string path)
    {
        var name = InvalidIdChars().Replace(
            Directory.Exists(path) ? new DirectoryInfo(path).Name : Path.GetFileNameWithoutExtension(path), "_");
        if (name.Trim('.', '_').Length == 0) throw new InvalidOperationException($"cannot name a module after {path}");

        // Staged outside modules/, so a half copied module is never listed.
        var staging = dir.TrimEnd(Path.DirectorySeparatorChar, Path.AltDirectorySeparatorChar) + ".installing";
        if (Directory.Exists(staging)) Directory.Delete(staging, true);
        try
        {
            Directory.CreateDirectory(staging);
            if (Directory.Exists(path)) CopyFolder(path, staging);
            else if (!File.Exists(path)) throw new FileNotFoundException($"{path} does not exist");
            else if (path.EndsWith(".zip", StringComparison.OrdinalIgnoreCase)) ZipFile.ExtractToDirectory(path, staging);
            else if (path.EndsWith(".dll", StringComparison.OrdinalIgnoreCase)) File.Copy(path, Path.Combine(staging, Path.GetFileName(path)));
            else throw new InvalidOperationException("a VRCFaceTracking module is a folder, a .zip file or a .dll file");

            // An archive often holds the module folder rather than its files.
            var root = staging;
            while (Directory.GetFiles(root).Length == 0 && Directory.GetDirectories(root).Length == 1)
                root = Directory.GetDirectories(root)[0];

            var target = Path.Combine(dir, name);
            var staged = Read(root) ?? throw new InvalidOperationException($"{path} contains no module assembly");
            if (!Loads(staged.DllPath))
                throw new InvalidOperationException($"{path} contains no VRCFaceTracking module the bridge can load");
            var id = IdOf(staged.Info, target);

            // The same module under another folder name would claim the ID twice.
            foreach (var old in Entries().Where(e => e.Id == id).ToList())
                Directory.Delete(Path.GetDirectoryName(old.DllPath)!, true);
            if (Directory.Exists(target)) Directory.Delete(target, true);
            Directory.CreateDirectory(dir);
            try
            {
                Directory.Move(root, target);
            }
            catch (IOException)
            {
                // Another volume, or the assembly is still held after the check.
                CopyFolder(root, target);
            }
        }
        finally
        {
            try
            {
                if (Directory.Exists(staging)) Directory.Delete(staging, true);
            }
            catch (Exception e) when (e is IOException or UnauthorizedAccessException)
            {
                logger.LogWarning(e, "Could not delete {path}", staging);
            }
        }
    }

    /// <summary>Removes the module with the given ID and its folder.</summary>
    public void Remove(string id)
    {
        var entry = Entries().FirstOrDefault(e => e.Id == id)
            ?? throw new InvalidOperationException($"this driver contains no module \"{id}\"");
        Directory.Delete(Path.GetDirectoryName(entry.DllPath)!, true);
    }

    private static void CopyFolder(string from, string to)
    {
        Directory.CreateDirectory(to);
        foreach (var file in Directory.GetFiles(from))
            File.Copy(file, Path.Combine(to, Path.GetFileName(file)), true);
        foreach (var sub in Directory.GetDirectories(from))
            CopyFolder(sub, Path.Combine(to, Path.GetFileName(sub)));
    }

    // Whether the assembly holds a module, without keeping it loaded: its
    // files are moved afterwards.
    private bool Loads(string dllPath)
    {
        var (ok, alive) = TryLoad(dllPath);
        for (var i = 0; i < 10 && alive.IsAlive; i++)
        {
            GC.Collect();
            GC.WaitForPendingFinalizers();
        }
        return ok;
    }

    // Not inlined, so nothing in Loads keeps the load context alive.
    [System.Runtime.CompilerServices.MethodImpl(System.Runtime.CompilerServices.MethodImplOptions.NoInlining)]
    private (bool, WeakReference) TryLoad(string dllPath)
    {
        var context = new ModuleLoadContext(dllPath, collectible: true);
        try
        {
            return (Instantiate(context, dllPath) != null, new WeakReference(context));
        }
        catch (Exception e)
        {
            logger.LogWarning(e, "Cannot load {path}", dllPath);
            return (false, new WeakReference(context));
        }
        finally
        {
            context.Unload();
        }
    }

    /// <summary>Loads and instantiates the module with the given ID.</summary>
    public ExtTrackingModule? Load(string id)
    {
        var entry = Entries().FirstOrDefault(e => e.Id == id);
        if (entry == null) return null;
        var module = Instantiate(new ModuleLoadContext(entry.DllPath, collectible: false), entry.DllPath);
        if (module != null) module.Logger = logger.Named(module.GetType().Name);
        return module;
    }

    private IEnumerable<Entry> Entries()
    {
        if (!Directory.Exists(dir)) yield break;
        foreach (var folder in Directory.GetDirectories(dir).Order(StringComparer.Ordinal))
        {
            var entry = Read(folder);
            if (entry == null)
            {
                logger.LogWarning("No module assembly in {folder}", folder);
                continue;
            }
            yield return entry;
        }
    }

    // Reads the module in folder: its module.json, if any, and its assembly.
    private Entry? Read(string folder)
    {
        var info = new InstalledModule();
        var json = Path.Combine(folder, "module.json");
        if (File.Exists(json))
        {
            try
            {
                info = JsonSerializer.Deserialize<InstalledModule>(File.ReadAllText(json), ReadOptions) ?? info;
            }
            catch (JsonException e)
            {
                logger.LogWarning(e, "Ignoring invalid {path}", json);
            }
        }
        var dll = FindDll(folder, info.DllFileName);
        return dll == null ? null : new Entry(IdOf(info, folder), dll, info);
    }

    // As VRCFaceTracking does: the named assembly, else the only one.
    private static string? FindDll(string folder, string? name)
    {
        if (!string.IsNullOrEmpty(name) && File.Exists(Path.Combine(folder, name))) return Path.Combine(folder, name);
        var dlls = Directory.GetFiles(folder, "*.dll");
        return dlls.Length == 1 ? dlls[0] : null;
    }

    /// <summary>
    /// A stable host ID: the VRCFaceTracking module ID, or the folder name
    /// for a local module without one. Host IDs may only contain letters,
    /// digits, '.', '_' and '-'.
    /// </summary>
    private static string IdOf(InstalledModule info, string folder) =>
        info.ModuleId != Guid.Empty
            ? "VRCFT-" + info.ModuleId.ToString("D")
            : "VRCFT-" + InvalidIdChars().Replace(Path.GetFileName(folder), "_");

    [GeneratedRegex("[^A-Za-z0-9._-]")]
    private static partial Regex InvalidIdChars();

    // As VRCFaceTracking does: the first ExtTrackingModule in the assembly.
    private ExtTrackingModule? Instantiate(ModuleLoadContext context, string dllPath)
    {
        var assembly = context.LoadFromAssemblyPath(dllPath);
        Type?[] types;
        try
        {
            types = assembly.GetTypes();
        }
        catch (ReflectionTypeLoadException e)
        {
            types = e.Types;
        }
        var type = types.FirstOrDefault(t => t != null && !t.IsAbstract && t.IsSubclassOf(typeof(ExtTrackingModule)));
        if (type == null)
        {
            logger.LogWarning("{path} contains no ExtTrackingModule", dllPath);
            return null;
        }
        return (ExtTrackingModule?)Activator.CreateInstance(type);
    }
}

/// <summary>
/// Loads one module with its own dependencies. The VRCFaceTracking
/// assemblies and the logging abstractions come from the bridge, so the
/// module's types match the ones the bridge uses.
/// </summary>
public sealed class ModuleLoadContext(string dllPath, bool collectible)
    : AssemblyLoadContext(Path.GetFileName(dllPath), collectible)
{
    private static readonly HashSet<string> Shared =
        ["VRCFaceTracking.Core", "VRCFaceTracking.SDK", "Microsoft.Extensions.Logging.Abstractions"];

    private readonly AssemblyDependencyResolver _resolver = new(dllPath);
    private readonly string _dir = Path.GetDirectoryName(dllPath)!;

    protected override Assembly? Load(AssemblyName name)
    {
        if (name.Name == null || Shared.Contains(name.Name)) return null;
        var path = _resolver.ResolveAssemblyToPath(name) ?? Existing(Path.Combine(_dir, name.Name + ".dll"));
        return path != null ? LoadFromAssemblyPath(path) : null;
    }

    protected override IntPtr LoadUnmanagedDll(string name)
    {
        var path = _resolver.ResolveUnmanagedDllToPath(name) ?? Existing(Path.Combine(_dir, name));
        return path != null ? LoadUnmanagedDllFromPath(path) : IntPtr.Zero;
    }

    private static string? Existing(string path) => File.Exists(path) ? path : null;
}
