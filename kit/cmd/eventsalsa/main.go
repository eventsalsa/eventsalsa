// Command eventsalsa installs Eventsalsa rules and skills and validates specs/ bundles and domain event schemas.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"

	"eventsalsa.dev/kit"
	"eventsalsa.dev/kit/eventcheck"
	"eventsalsa.dev/kit/speccheck"
)

var (
	version = "dev"
	commit  = ""
	date    = ""
)

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		printUsage(stdout)
		return errors.New("eventsalsa: missing subcommand (init, sync, list, check-events, check-specs, version)")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stdout)
	case "sync":
		return runSync(args[1:], stdout)
	case "list":
		return runList(args[1:], stdout)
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
		return fmt.Errorf("eventsalsa: unknown subcommand %q (want init, sync, list, check-events, check-specs, or version)", args[0])
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: eventsalsa <init|sync|list|check-events|check-specs|version> [flags]")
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

func runInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	targetsFlag := fs.String("targets", "none", "Optional compatibility symlink targets over AGENTS.md/.agents (claude, all, or none)")
	packsFlag := fs.String("packs", "", "Optional comma-separated add-on packs (see 'eventsalsa list', or none)")
	addonsFlag := fs.String("addons", "", "Optional comma-separated add-ons (see 'eventsalsa list', all, or none)")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa init [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa init: unexpected positional arguments %v (use -dir)", fs.Args())
	}
	targets, err := kit.ParseTargets(*targetsFlag)
	if err != nil {
		return err
	}
	packs, addons, err := resolveRequestedPacksAndAddons(*dir, *packsFlag, *addonsFlag, false)
	if err != nil {
		return err
	}
	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Targets:    targets,
		Packs:      packs,
		Addons:     addons,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func runSync(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	targetsFlag := fs.String("targets", "", "Optional comma-separated compatibility targets (claude, all, or none; defaults to detected)")
	packsFlag := fs.String("packs", "", "Optional comma-separated add-on packs (overrides detected add-ons; pass 'none' to clear)")
	addonsFlag := fs.String("addons", "", "Optional comma-separated add-ons (overrides detected add-ons unless both flags are omitted; pass 'none' to clear)")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: eventsalsa sync [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("eventsalsa sync: unexpected positional arguments %v (use -dir)", fs.Args())
	}
	var targets []kit.Target
	if strings.TrimSpace(*targetsFlag) == "" {
		targets = kit.DetectInstalledTargets(*dir)
	} else {
		var err error
		targets, err = kit.ParseTargets(*targetsFlag)
		if err != nil {
			return err
		}
	}
	packs, addons, err := resolveRequestedPacksAndAddons(*dir, *packsFlag, *addonsFlag, true)
	if err != nil {
		return err
	}
	actions, err := kit.Install(kit.InstallOptions{
		ProjectDir: *dir,
		Targets:    targets,
		Packs:      packs,
		Addons:     addons,
		DryRun:     *dryRun,
	})
	if err != nil {
		return err
	}
	return printActions(stdout, actions, *dryRun)
}

func resolveRequestedPacksAndAddons(
	dir, packsFlag, addonsFlag string,
	syncMode bool,
) ([]kit.Pack, []kit.Addon, error) {
	trimmedPacks := strings.TrimSpace(packsFlag)
	trimmedAddons := strings.TrimSpace(addonsFlag)
	if syncMode && trimmedPacks == "" && trimmedAddons == "" {
		addons, err := kit.DetectInstalledAddons(dir)
		if err != nil {
			return nil, nil, err
		}
		return nil, addons, nil
	}
	packs, err := kit.ParsePacks(packsFlag)
	if err != nil {
		return nil, nil, err
	}
	if len(packs) > 0 && strings.EqualFold(trimmedAddons, "none") {
		return nil, nil, errors.New(`eventsalsa: cannot combine -packs with -addons none`)
	}
	addons, err := kit.ParseAddons(addonsFlag)
	if err != nil {
		return nil, nil, err
	}
	return packs, addons, nil
}

func runList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	if helped, err := parseFlags(fs, "Usage: eventsalsa list", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	skills, err := kit.Skills()
	if err != nil {
		return err
	}
	addons, err := kit.Addons()
	if err != nil {
		return err
	}
	targets := kit.AllTargets()
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = string(t)
	}
	_, _ = fmt.Fprintln(stdout, "Baseline: AGENTS.md, .agents/skills/ (always installed)")
	_, _ = fmt.Fprintf(stdout, "Targets:  %s (optional compatibility symlinks)\n", strings.Join(names, ", "))
	_, _ = fmt.Fprintln(stdout, "Rules:   eventsalsa (Clean Architecture, CQRS & event schema invariants)")
	_, _ = fmt.Fprintf(stdout, "Skills (%d):\n", len(skills))
	for _, sk := range skills {
		_, _ = fmt.Fprintf(stdout, "  - %-24s %s\n", sk.Name, sk.Description)
	}
	packs := kit.AllPacks()
	_, _ = fmt.Fprintf(stdout, "Packs (%d, opt-in via -packs):\n", len(packs))
	for _, p := range packs {
		addonNames := make([]string, len(p.Addons))
		for i, a := range p.Addons {
			addonNames[i] = string(a)
		}
		_, _ = fmt.Fprintf(stdout, "  - %-24s %s [%s]\n", p.ID, p.Description, strings.Join(addonNames, ", "))
	}
	_, _ = fmt.Fprintf(stdout, "Add-ons (%d, opt-in via -addons):\n", len(addons))
	for i := range addons {
		_, _ = fmt.Fprintf(stdout, "  - %-24s %s\n", addons[i].ID, addons[i].Description)
	}
	return nil
}

func runCheckEvents(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-events", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Go service root, monorepo root, or standalone events directory")
	against := fs.String("against", "", "Baseline git ref (.git#branch=main, main, HEAD~1) or directory")
	specs := fs.String("specs", "", "Optional .choreo spec file or directory (auto-detects **/*.choreo under -dir)")
	discovery := fs.String("discovery", string(eventcheck.DiscoveryAuto), "Discovery mode (auto or eventmap-gen)")
	skipEncryptionParity := fs.Bool("skip-encryption-parity", false, "Skip EVENT006 encryption-codec parity checks (confirmed state-based contexts auto-skip; use this flag for custom persistence)")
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
		Dir:                  *dir,
		Against:              *against,
		Specs:                *specs,
		Discovery:            eventcheck.DiscoveryMode(*discovery),
		SkipEncryptionParity: *skipEncryptionParity,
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
