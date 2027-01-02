// Command eventsalsa installs cryptographically verified Eventsalsa styles and add-ons
// with a .eventsalsa lockfile, and validates specs/ bundles and domain event schemas.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"slices"
	"sort"
	"strings"

	"eventsalsa.dev/kit"
	"eventsalsa.dev/kit/bundle"
	"eventsalsa.dev/kit/eventcheck"
	"eventsalsa.dev/kit/registry"
	"eventsalsa.dev/kit/speccheck"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	if err := runWithOptions(context.Background(), os.Args[1:], os.Stdout, &registry.ClientOptions{}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runWithOptions(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	if len(args) == 0 {
		printUsage(stdout)
		return errors.New("eventsalsa: missing subcommand (init, add, remove, upgrade, sync, list, check-events, check-specs, version)")
	}
	switch args[0] {
	case "init":
		return runInit(ctx, args[1:], stdout, regOpts)
	case "add":
		return runAdd(ctx, args[1:], stdout, regOpts)
	case "remove":
		return runRemove(ctx, args[1:], stdout, regOpts)
	case "upgrade":
		return runUpgrade(ctx, args[1:], stdout, regOpts)
	case "sync":
		return runSync(ctx, args[1:], stdout, regOpts)
	case "list":
		return runList(ctx, args[1:], stdout, regOpts)
	case "check-events":
		return runCheckEvents(args[1:], stdout)
	case "check-specs":
		return runCheckSpecs(args[1:], stdout)
	case "version", "-version", "--version":
		return runVersion(args[1:], stdout)
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf("eventsalsa: unknown subcommand %q (want init, add, remove, upgrade, sync, list, check-events, check-specs, or version)", args[0])
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: eventsalsa <init|add|remove|upgrade|sync|list|check-events|check-specs|version> [flags]")
}

func runVersion(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	if helped, err := parseFlags(fs, "Usage: eventsalsa version", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa version: unexpected arguments %v", fs.Args())
	}
	_, err := fmt.Fprintln(stdout, formatVersion(version, commit, date, readBuildInfo()))
	return err
}

func readBuildInfo() *debug.BuildInfo {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return nil
	}
	return info
}

func formatVersion(ver, rev, built string, info *debug.BuildInfo) string {
	v := strings.TrimSpace(ver)
	c := strings.TrimSpace(rev)
	d := strings.TrimSpace(built)
	if info != nil {
		if (v == "" || v == "dev") && info.Main.Version != "" && info.Main.Version != "(devel)" {
			v = strings.TrimPrefix(info.Main.Version, "v")
		}
		for _, s := range info.Settings {
			switch s.Key {
			case "vcs.revision":
				if c == "" {
					c = s.Value
				}
			case "vcs.time":
				if d == "" {
					d = s.Value
				}
			}
		}
	}
	if v == "" {
		v = "dev"
	}
	var meta []string
	if c != "" {
		meta = append(meta, "commit "+c)
	}
	if d != "" {
		meta = append(meta, "built "+d)
	}
	if len(meta) == 0 {
		return fmt.Sprintf("eventsalsa version %s", v)
	}
	return fmt.Sprintf("eventsalsa version %s (%s)", v, strings.Join(meta, ", "))
}

func runInit(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	styleFlag := fs.String("style", "", "Required style bundle specifier (<name>, <name>@<major>, <name>@<X.Y.Z>, or ./path)")
	addonsFlag := fs.String("addons", "", "Optional comma-separated add-on bundle specifiers")
	targetsFlag := fs.String("targets", "none", "Optional compatibility symlink targets over AGENTS.md/.agents (claude, all, or none)")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa init -style <spec> [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa init: unexpected positional arguments %v (use -dir)", fs.Args())
	}
	if strings.TrimSpace(*styleFlag) == "" {
		return errors.New("eventsalsa init: -style is required (for example: eventsalsa init -style timba)")
	}
	targets, err := kit.ParseTargets(*targetsFlag)
	if err != nil {
		return err
	}

	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}

	styleBundle, err := resolveAndLoad(ctx, client, bundle.KindStyle, *styleFlag, "")
	if err != nil {
		return err
	}

	var addons []kit.Bundle
	seen := make(map[string]bool)
	for _, rawSpec := range splitCSV(*addonsFlag) {
		ab, aErr := resolveAndLoad(ctx, client, bundle.KindAddon, rawSpec, "")
		if aErr != nil {
			return aErr
		}
		if seen[ab.Name] {
			return fmt.Errorf("eventsalsa init: duplicate add-on %q", ab.Name)
		}
		seen[ab.Name] = true
		addons = append(addons, ab)
	}

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Style:      styleBundle,
		Addons:     addons,
		Targets:    targets,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func runAdd(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa add [flags] <addon[@ver|./path]>", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() != 1 {
		return errors.New("eventsalsa add: expected exactly one add-on argument (<addon[@ver|./path]>)")
	}
	spec := fs.Arg(0)

	lf, err := kit.ReadLockfile(*dir)
	if err != nil {
		return err
	}
	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}

	newAddon, err := resolveAndLoad(ctx, client, bundle.KindAddon, spec, "")
	if err != nil {
		return err
	}
	for _, existing := range lf.Addons {
		if existing.Name == newAddon.Name {
			return fmt.Errorf("eventsalsa add: add-on %q is already installed (use 'eventsalsa upgrade %s' to change version)", newAddon.Name, spec)
		}
	}

	styleBundle, err := loadLockedBundle(ctx, client, bundle.KindStyle, &lf.Style, true)
	if err != nil {
		return err
	}
	addons := make([]kit.Bundle, 0, len(lf.Addons)+1)
	for i := range lf.Addons {
		ab, lErr := loadLockedBundle(ctx, client, bundle.KindAddon, &lf.Addons[i], true)
		if lErr != nil {
			return lErr
		}
		addons = append(addons, ab)
	}
	addons = append(addons, newAddon)

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Style:      styleBundle,
		Addons:     addons,
		Targets:    lf.Targets,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func runRemove(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa remove [flags] <addon>", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() != 1 {
		return errors.New("eventsalsa remove: expected exactly one add-on name")
	}
	targetName := strings.TrimSpace(fs.Arg(0))

	lf, err := kit.ReadLockfile(*dir)
	if err != nil {
		return err
	}
	var remaining []kit.LockedEntry
	removed := false
	for _, entry := range lf.Addons {
		if entry.Name == targetName {
			removed = true
			continue
		}
		remaining = append(remaining, entry)
	}
	if !removed {
		return fmt.Errorf("eventsalsa remove: add-on %q is not installed in %s", targetName, kit.LockfileName)
	}

	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}
	styleBundle, err := loadLockedBundle(ctx, client, bundle.KindStyle, &lf.Style, true)
	if err != nil {
		return err
	}
	addons := make([]kit.Bundle, 0, len(remaining))
	for i := range remaining {
		ab, lErr := loadLockedBundle(ctx, client, bundle.KindAddon, &remaining[i], true)
		if lErr != nil {
			return lErr
		}
		addons = append(addons, ab)
	}

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Style:      styleBundle,
		Addons:     addons,
		Targets:    lf.Targets,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func runUpgrade(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("upgrade", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	locked := fs.Bool("locked", false, "Reconcile disk strictly to .eventsalsa without bumping versions")
	styleFlag := fs.String("style", "", "Optional style selector to switch styles or jump major version")
	targetsFlag := fs.String("targets", "", "Optional compatibility symlink targets (claude, all, or none; defaults to .eventsalsa)")
	if helped, err := parseFlags(fs, "Usage: eventsalsa upgrade [flags] [<addon[@ver|./path]>...]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}

	if *locked && (strings.TrimSpace(*styleFlag) != "" || strings.TrimSpace(*targetsFlag) != "" || fs.NArg() > 0) {
		return errors.New("eventsalsa upgrade: -locked cannot be combined with -style, -targets, or add-on arguments")
	}

	lf, err := kit.ReadLockfile(*dir)
	if err != nil {
		return err
	}
	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}

	targets := lf.Targets
	if strings.TrimSpace(*targetsFlag) != "" {
		targets, err = kit.ParseTargets(*targetsFlag)
		if err != nil {
			return err
		}
	}

	var styleBundle kit.Bundle
	var addons []kit.Bundle

	if *locked {
		styleBundle, addons, err = resolveLockedUpgrade(ctx, client, lf)
	} else {
		styleBundle, addons, err = resolveNormalUpgrade(ctx, client, lf, *styleFlag, fs.Args())
	}
	if err != nil {
		return err
	}

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Style:      styleBundle,
		Addons:     addons,
		Targets:    targets,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func runSync(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa sync [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa sync: unexpected positional arguments %v (use -dir)", fs.Args())
	}

	lf, err := kit.ReadLockfile(*dir)
	if err != nil {
		return err
	}
	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}
	styleBundle, addons, err := resolveLockedUpgrade(ctx, client, lf)
	if err != nil {
		return err
	}

	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Style:      styleBundle,
		Addons:     addons,
		Targets:    lf.Targets,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func resolveLockedUpgrade(
	ctx context.Context,
	client *registry.Client,
	lf *kit.Lockfile,
) (styleBundle kit.Bundle, addons []kit.Bundle, err error) {
	styleBundle, err = loadLockedBundle(ctx, client, bundle.KindStyle, &lf.Style, true)
	if err != nil {
		return kit.Bundle{}, nil, err
	}
	addons = make([]kit.Bundle, 0, len(lf.Addons))
	for i := range lf.Addons {
		ab, lErr := loadLockedBundle(ctx, client, bundle.KindAddon, &lf.Addons[i], true)
		if lErr != nil {
			return kit.Bundle{}, nil, lErr
		}
		addons = append(addons, ab)
	}
	return styleBundle, addons, nil
}

func resolveNormalUpgrade(
	ctx context.Context,
	client *registry.Client,
	lf *kit.Lockfile,
	styleFlag string,
	addonArgs []string,
) (styleBundle kit.Bundle, addons []kit.Bundle, err error) {
	if strings.TrimSpace(styleFlag) != "" {
		styleBundle, err = resolveAndLoad(ctx, client, bundle.KindStyle, styleFlag, "")
	} else {
		styleBundle, err = upgradeLockedEntry(ctx, client, bundle.KindStyle, &lf.Style)
	}
	if err != nil {
		return kit.Bundle{}, nil, err
	}

	if len(addonArgs) == 0 {
		addons, err = upgradeAllAddons(ctx, client, lf.Addons)
	} else {
		addons, err = upgradeSelectedAddons(ctx, client, lf.Addons, addonArgs)
	}
	if err != nil {
		return kit.Bundle{}, nil, err
	}
	return styleBundle, addons, nil
}

func upgradeAllAddons(ctx context.Context, client *registry.Client, locked []kit.LockedEntry) ([]kit.Bundle, error) {
	sorted := append([]kit.LockedEntry(nil), locked...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	out := make([]kit.Bundle, 0, len(sorted))
	for i := range sorted {
		ab, err := upgradeLockedEntry(ctx, client, bundle.KindAddon, &sorted[i])
		if err != nil {
			return nil, err
		}
		out = append(out, ab)
	}
	return out, nil
}

func upgradeSelectedAddons(
	ctx context.Context,
	client *registry.Client,
	locked []kit.LockedEntry,
	addonArgs []string,
) ([]kit.Bundle, error) {
	byName := make(map[string]*kit.LockedEntry, len(locked))
	for i := range locked {
		byName[locked[i].Name] = &locked[i]
	}

	resolved := make(map[string]kit.Bundle, len(locked))
	for _, rawSpec := range addonArgs {
		ab, err := resolveAddonUpgradeArg(ctx, client, byName, rawSpec)
		if err != nil {
			return nil, err
		}
		if _, dup := resolved[ab.Name]; dup {
			return nil, fmt.Errorf("eventsalsa upgrade: duplicate add-on %q in arguments", ab.Name)
		}
		resolved[ab.Name] = ab
	}

	names := make([]string, 0, len(locked))
	for i := range locked {
		entry := &locked[i]
		names = append(names, entry.Name)
		if _, overridden := resolved[entry.Name]; overridden {
			continue
		}
		ab, err := loadLockedBundle(ctx, client, bundle.KindAddon, entry, true)
		if err != nil {
			return nil, err
		}
		resolved[entry.Name] = ab
	}
	sort.Strings(names)
	out := make([]kit.Bundle, 0, len(names))
	for _, name := range names {
		out = append(out, resolved[name])
	}
	return out, nil
}

func resolveAddonUpgradeArg(
	ctx context.Context,
	client *registry.Client,
	byName map[string]*kit.LockedEntry,
	rawSpec string,
) (kit.Bundle, error) {
	sel, err := registry.ParseSelector(rawSpec)
	if err != nil {
		return kit.Bundle{}, err
	}
	var ab kit.Bundle
	if sel.Source == registry.SourceLocal || sel.Pin != registry.PinLatest {
		ab, err = resolveSelectorAndLoad(ctx, client, bundle.KindAddon, &sel, "")
	} else {
		existing, ok := byName[sel.Name]
		if !ok {
			return kit.Bundle{}, fmt.Errorf("eventsalsa upgrade: add-on %q is not installed (use 'eventsalsa add %s')", sel.Name, rawSpec)
		}
		ab, err = upgradeLockedEntry(ctx, client, bundle.KindAddon, existing)
	}
	if err != nil {
		return kit.Bundle{}, err
	}
	if _, ok := byName[ab.Name]; !ok {
		return kit.Bundle{}, fmt.Errorf("eventsalsa upgrade: add-on %q is not installed (use 'eventsalsa add %s')", ab.Name, rawSpec)
	}
	return ab, nil
}

func upgradeLockedEntry(
	ctx context.Context,
	client *registry.Client,
	kind bundle.Kind,
	entry *kit.LockedEntry,
) (kit.Bundle, error) {
	if entry.EffectiveSource() == kit.SourceLocal {
		return resolveAndLoad(ctx, client, kind, entry.Path, "")
	}
	major, _, _ := strings.Cut(entry.Version, ".")
	sel, err := registry.ParseSelector(fmt.Sprintf("%s@%s", entry.Name, major))
	if err != nil {
		return kit.Bundle{}, err
	}
	b, err := resolveSelectorAndLoad(ctx, client, kind, &sel, "")
	if err != nil {
		return kit.Bundle{}, err
	}
	if b.Version == entry.Version && b.SHA256 != entry.SHA256 {
		return kit.Bundle{}, fmt.Errorf(
			"eventsalsa: sha256 mismatch for %s %s@%s: got %s, lockfile expects %s",
			kind, entry.Name, entry.Version, b.SHA256, entry.SHA256,
		)
	}
	return b, nil
}

func loadLockedBundle(
	ctx context.Context,
	client *registry.Client,
	kind bundle.Kind,
	entry *kit.LockedEntry,
	verifySHA bool,
) (kit.Bundle, error) {
	if entry.EffectiveSource() == kit.SourceLocal {
		return resolveAndLoad(ctx, client, kind, entry.Path, "")
	}
	sel, err := registry.ParseSelector(fmt.Sprintf("%s@%s", entry.Name, entry.Version))
	if err != nil {
		return kit.Bundle{}, err
	}
	wantSHA := ""
	if verifySHA {
		wantSHA = entry.SHA256
	}
	return resolveSelectorAndLoad(ctx, client, kind, &sel, wantSHA)
}

func resolveAndLoad(
	ctx context.Context,
	client *registry.Client,
	kind bundle.Kind,
	rawSpec string,
	wantSHA string,
) (kit.Bundle, error) {
	sel, err := registry.ParseSelector(rawSpec)
	if err != nil {
		return kit.Bundle{}, err
	}
	return resolveSelectorAndLoad(ctx, client, kind, &sel, wantSHA)
}

func resolveSelectorAndLoad(
	ctx context.Context,
	client *registry.Client,
	kind bundle.Kind,
	sel *registry.Selector,
	wantSHA string,
) (kit.Bundle, error) {
	rb, err := client.Resolve(ctx, kind, sel)
	if err != nil {
		return kit.Bundle{}, err
	}
	if rb.Source == registry.SourceLocal {
		return kit.LoadBundleDir(rb.Dir, kit.SourceLocal, rb.LocalPath, "")
	}
	if wantSHA != "" && rb.SHA256 != wantSHA {
		return kit.Bundle{}, fmt.Errorf(
			"eventsalsa: locked sha256 mismatch for %s %s@%s: got %s, %s expects %s",
			kind, rb.Name, rb.Version, rb.SHA256, kit.LockfileName, wantSHA,
		)
	}
	b, err := kit.LoadBundleArchive(rb.ArchiveBytes, rb.Name, rb.SHA256)
	if err != nil {
		return kit.Bundle{}, err
	}
	if b.Kind != rb.Kind || b.Name != rb.Name {
		return kit.Bundle{}, fmt.Errorf(
			"eventsalsa: extracted bundle %s/%s does not match verified manifest %s/%s",
			b.Kind, b.Name, rb.Kind, rb.Name,
		)
	}
	if rb.Manifest != nil {
		if err := verifyManifestContentsMatch(&b, rb.Manifest); err != nil {
			return kit.Bundle{}, err
		}
	}
	b.Version = rb.Version
	return b, nil
}

func verifyManifestContentsMatch(b *kit.Bundle, m *bundle.Manifest) error {
	gotSkills := make([]string, len(b.Skills))
	for i := range b.Skills {
		gotSkills[i] = b.Skills[i].Name
	}
	sort.Strings(gotSkills)
	wantSkills := append([]string(nil), m.Skills...)
	sort.Strings(wantSkills)
	if !slices.Equal(gotSkills, wantSkills) {
		return fmt.Errorf(
			"eventsalsa: extracted bundle %s skills %v do not match verified manifest %v",
			b.Name, gotSkills, wantSkills,
		)
	}

	gotWorkflow := make([]string, 0, len(b.Workflow))
	for stage := range b.Workflow {
		gotWorkflow = append(gotWorkflow, bundle.WorkflowStagePath(stage))
	}
	sort.Strings(gotWorkflow)
	if !slices.Equal(gotWorkflow, m.Workflow) {
		return fmt.Errorf(
			"eventsalsa: extracted bundle %s workflow hooks %v do not match verified manifest %v",
			b.Name, gotWorkflow, m.Workflow,
		)
	}
	return nil
}

type listOutput struct {
	Styles []registry.CatalogItem `json:"styles"`
	Addons []registry.CatalogItem `json:"addons"`
}

func runList(ctx context.Context, args []string, stdout io.Writer, regOpts *registry.ClientOptions) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "Output catalog as JSON")
	if helped, err := parseFlags(fs, "Usage: eventsalsa list [-json]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa list: unexpected arguments %v", fs.Args())
	}

	client, err := registry.NewClient(regOpts)
	if err != nil {
		return err
	}
	stylesCat, err := client.FetchCatalog(ctx, bundle.KindStyle)
	if err != nil {
		return err
	}
	addonsCat, err := client.FetchCatalog(ctx, bundle.KindAddon)
	if err != nil {
		return err
	}

	if *jsonOut {
		payload := listOutput{
			Styles: stylesCat.Items,
			Addons: addonsCat.Items,
		}
		if payload.Styles == nil {
			payload.Styles = []registry.CatalogItem{}
		}
		if payload.Addons == nil {
			payload.Addons = []registry.CatalogItem{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(payload)
	}

	_, _ = fmt.Fprintf(stdout, "Styles (%d):\n", len(stylesCat.Items))
	for _, item := range stylesCat.Items {
		ver := item.Latest
		if ver == "" {
			ver = "unreleased"
		}
		_, _ = fmt.Fprintf(stdout, "  - %-20s %-10s %s\n", item.Name, ver, item.Description)
	}
	_, _ = fmt.Fprintf(stdout, "Add-ons (%d):\n", len(addonsCat.Items))
	for _, item := range addonsCat.Items {
		ver := item.Latest
		if ver == "" {
			ver = "unreleased"
		}
		_, _ = fmt.Fprintf(stdout, "  - %-20s %-10s %s\n", item.Name, ver, item.Description)
	}
	return nil
}

func runCheckEvents(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-events", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Go service root, monorepo root, or standalone events directory")
	against := fs.String("against", "", "Baseline git ref (.git#branch=main, main, HEAD~1) or directory")
	specs := fs.String("specs", "", "Optional .choreo spec file or directory (auto-detects **/*.choreo under -dir)")
	discovery := fs.String("discovery", string(eventcheck.DiscoveryAuto), "Discovery mode (auto or eventmap-gen)")
	format := fs.String("format", "text", "Output format (text or json)")
	if helped, err := parseFlags(fs, "Usage: eventsalsa check-events [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf(
			"eventsalsa check-events: unexpected positional arguments %v (use -dir, -against, or -specs)",
			fs.Args(),
		)
	}
	if *discovery != string(eventcheck.DiscoveryAuto) && *discovery != string(eventcheck.DiscoveryEventmapGen) {
		return fmt.Errorf("eventsalsa check-events: unsupported -discovery %q (want auto or eventmap-gen)", *discovery)
	}
	if *format != "text" && *format != "json" {
		return fmt.Errorf("eventsalsa check-events: unsupported -format %q (want text or json)", *format)
	}

	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:       *dir,
		Against:   *against,
		Specs:     *specs,
		Discovery: eventcheck.DiscoveryMode(*discovery),
	})
	if err != nil {
		return err
	}
	if *format == "json" {
		if violations == nil {
			violations = []eventcheck.Violation{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if eErr := enc.Encode(violations); eErr != nil {
			return eErr
		}
	} else {
		for i := range violations {
			_, _ = fmt.Fprintln(stdout, violations[i].String())
		}
	}
	if len(violations) > 0 {
		return fmt.Errorf("eventsalsa check-events failed: %d violation(s)", len(violations))
	}
	if *format == "text" {
		_, _ = fmt.Fprintf(stdout, "Event schema check passed (%s)\n", *dir)
	}
	return nil
}

func runCheckSpecs(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-specs", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Go service root or monorepo root directory to scan for specs/")
	specs := fs.String("specs", "", "Optional explicit specs directory (auto-detects **/specs under -dir)")
	levelFlag := fs.String("level", string(speccheck.LevelStrict), "Strictness level (strict or loose)")
	format := fs.String("format", "text", "Output format (text or json)")
	if helped, err := parseFlags(fs, "Usage: eventsalsa check-specs [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa check-specs: unexpected positional arguments %v (use -dir or -specs)", fs.Args())
	}
	level, err := speccheck.ParseLevel(*levelFlag)
	if err != nil {
		return err
	}
	if *format != "text" && *format != "json" {
		return fmt.Errorf("eventsalsa check-specs: unsupported -format %q (want text or json)", *format)
	}

	violations, err := speccheck.Check(speccheck.Options{
		Dir:   *dir,
		Specs: *specs,
		Level: level,
	})
	if err != nil {
		return err
	}
	if *format == "json" {
		if violations == nil {
			violations = []speccheck.Violation{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if eErr := enc.Encode(violations); eErr != nil {
			return eErr
		}
	} else {
		for i := range violations {
			_, _ = fmt.Fprintln(stdout, violations[i].String())
		}
	}
	if len(violations) > 0 {
		return fmt.Errorf("eventsalsa check-specs failed: %d violation(s)", len(violations))
	}
	if *format == "text" {
		target := *dir
		if strings.TrimSpace(*specs) != "" {
			target = *specs
		}
		_, _ = fmt.Fprintf(stdout, "Specs bundle check passed (%s)\n", target)
	}
	return nil
}

func splitCSV(raw string) []string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil
	}
	parts := strings.Split(trimmed, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		clean := strings.TrimSpace(p)
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func parseFlags(fs *flag.FlagSet, usage string, args []string, stdout io.Writer) (bool, error) {
	fs.SetOutput(io.Discard)
	err := fs.Parse(args)
	if err == nil {
		return false, nil
	}
	if errors.Is(err, flag.ErrHelp) {
		_, _ = fmt.Fprintln(stdout, usage)
		fs.SetOutput(stdout)
		fs.PrintDefaults()
		return true, nil
	}
	return false, err
}

func printActions(stdout io.Writer, actions []kit.FileAction, dryRun bool) error {
	prefix := ""
	if dryRun {
		prefix = "[dry-run] "
	}
	for _, act := range actions {
		if _, err := fmt.Fprintf(stdout, "%s%-9s %s\n", prefix, act.Status, act.Path); err != nil {
			return err
		}
	}
	return nil
}
