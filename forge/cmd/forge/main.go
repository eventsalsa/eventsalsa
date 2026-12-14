// Command forge installs Eventsalsa AI Factory rules and skills and enforces Clean Architecture import rules.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"eventsalsa.dev/forge"
	"eventsalsa.dev/forge/arch"
	"eventsalsa.dev/forge/eventcheck"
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
		return errors.New("forge: missing subcommand (init, sync, list, check-arch, check-events)")
	}
	switch args[0] {
	case "init":
		return runInit(args[1:], stdout)
	case "sync":
		return runSync(args[1:], stdout)
	case "list":
		return runList(args[1:], stdout)
	case "check-arch":
		return runCheckArch(args[1:], stdout)
	case "check-events":
		return runCheckEvents(args[1:], stdout)
	case "-h", "--help", "help":
		printUsage(stdout)
		return nil
	default:
		return fmt.Errorf("forge: unknown subcommand %q (want init, sync, list, check-arch, or check-events)", args[0])
	}
}

func printUsage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: forge <init|sync|list|check-arch|check-events> [flags]")
}

func runInit(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Target Go project directory")
	targetsFlag := fs.String("targets", "all", "Comma-separated AI targets (agents-md,antigravity,claude,cursor,zed,all)")
	packsFlag := fs.String("packs", "", "Optional comma-separated add-on packs (see 'forge list', or none)")
	addonsFlag := fs.String("addons", "", "Optional comma-separated add-ons (see 'forge list', all, or none)")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: forge init [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	targets, err := forge.ParseTargets(*targetsFlag)
	if err != nil {
		return err
	}
	packs, addons, err := resolveRequestedPacksAndAddons(*dir, *packsFlag, *addonsFlag, false)
	if err != nil {
		return err
	}
	actions, err := forge.Install(forge.InstallOptions{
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
	targetsFlag := fs.String("targets", "", "Optional comma-separated targets (defaults to detected targets)")
	packsFlag := fs.String("packs", "", "Optional comma-separated add-on packs (overrides detected add-ons; pass 'none' to clear)")
	addonsFlag := fs.String("addons", "", "Optional comma-separated add-ons (overrides detected add-ons unless both flags are omitted; pass 'none' to clear)")
	dryRun := fs.Bool("dry-run", false, "Preview file actions without writing")
	if helped, err := parseFlags(fs, "Usage: forge sync [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	var targets []forge.Target
	if strings.TrimSpace(*targetsFlag) == "" {
		targets = forge.DetectInstalledTargets(*dir)
	} else {
		var err error
		targets, err = forge.ParseTargets(*targetsFlag)
		if err != nil {
			return err
		}
	}
	packs, addons, err := resolveRequestedPacksAndAddons(*dir, *packsFlag, *addonsFlag, true)
	if err != nil {
		return err
	}
	actions, err := forge.Install(forge.InstallOptions{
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
) ([]forge.Pack, []forge.Addon, error) {
	trimmedPacks := strings.TrimSpace(packsFlag)
	trimmedAddons := strings.TrimSpace(addonsFlag)
	if syncMode && trimmedPacks == "" && trimmedAddons == "" {
		return nil, forge.DetectInstalledAddons(dir), nil
	}
	packs, err := forge.ParsePacks(packsFlag)
	if err != nil {
		return nil, nil, err
	}
	if len(packs) > 0 && strings.EqualFold(trimmedAddons, "none") {
		return nil, nil, errors.New(`forge: cannot combine -packs with -addons none`)
	}
	addons, err := forge.ParseAddons(addonsFlag)
	if err != nil {
		return nil, nil, err
	}
	return packs, addons, nil
}

func runList(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	if helped, err := parseFlags(fs, "Usage: forge list", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	skills, err := forge.Skills()
	if err != nil {
		return err
	}
	addons, err := forge.Addons()
	if err != nil {
		return err
	}
	targets := forge.AllTargets()
	names := make([]string, len(targets))
	for i, t := range targets {
		names[i] = string(t)
	}
	_, _ = fmt.Fprintf(stdout, "Targets: %s\n", strings.Join(names, ", "))
	_, _ = fmt.Fprintln(stdout, "Rules:   eventsalsa (FORGE001-FORGE006)")
	_, _ = fmt.Fprintf(stdout, "Skills (%d):\n", len(skills))
	for _, sk := range skills {
		_, _ = fmt.Fprintf(stdout, "  - %-24s %s\n", sk.Name, sk.Description)
	}
	packs := forge.AllPacks()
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

func runCheckArch(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-arch", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Go service or example directory containing or under a go.mod")
	format := fs.String("format", "text", "Output format (text or json)")
	if helped, err := parseFlags(fs, "Usage: forge check-arch [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if *format != "text" && *format != "json" {
		return fmt.Errorf("forge check-arch: unsupported -format %q (want text or json)", *format)
	}

	violations, err := arch.CheckDir(*dir)
	if err != nil {
		return err
	}
	if *format == "json" {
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
		return fmt.Errorf("forge check-arch failed: %d violation(s)", len(violations))
	}
	if *format == "text" {
		_, _ = fmt.Fprintf(stdout, "Clean Architecture check passed (%s)\n", *dir)
	}
	return nil
}

func runCheckEvents(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check-events", flag.ContinueOnError)
	dir := fs.String("dir", ".", "Go service root or domain/events directory")
	against := fs.String("against", "", "Baseline git ref (.git#branch=main, main, HEAD~1) or directory")
	specs := fs.String("specs", "", "Optional .choreo spec file or directory (auto-detects ./specs or internal/*/*.choreo)")
	format := fs.String("format", "text", "Output format (text or json)")
	if helped, err := parseFlags(fs, "Usage: forge check-events [flags]", args, stdout); err != nil {
		return err
	} else if helped {
		return nil
	}
	if *format != "text" && *format != "json" {
		return fmt.Errorf("forge check-events: unsupported -format %q (want text or json)", *format)
	}

	violations, err := eventcheck.Check(eventcheck.Options{
		Dir:     *dir,
		Against: *against,
		Specs:   *specs,
	})
	if err != nil {
		return err
	}
	if *format == "json" {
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
		return fmt.Errorf("forge check-events failed: %d violation(s)", len(violations))
	}
	if *format == "text" {
		_, _ = fmt.Fprintf(stdout, "Event schema check passed (%s)\n", *dir)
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

func printActions(stdout io.Writer, actions []forge.FileAction, dryRun bool) error {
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
