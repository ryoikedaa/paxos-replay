package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/ryoikedaa/paxos-failure-replay/internal/sim"
	"github.com/ryoikedaa/paxos-failure-replay/internal/suite"
	"github.com/ryoikedaa/paxos-failure-replay/internal/trace"
	"github.com/ryoikedaa/paxos-failure-replay/internal/variant"
	"github.com/ryoikedaa/paxos-failure-replay/internal/version"
)

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(4)
	}
	switch os.Args[1] {
	case "replay":
		os.Exit(cmdReplay(os.Args[2:]))
	case "suite":
		os.Exit(cmdSuite(os.Args[2:]))
	case "-h", "--help", "help":
		usage(os.Stdout)
		os.Exit(0)
	default:
		usage(os.Stderr)
		os.Exit(4)
	}
}

func usage(w io.Writer) {
	fmt.Fprintf(w, "paxos-failure-replay %s\n", version.Version)
	fmt.Fprintln(w, "usage:")
	fmt.Fprintln(w, "  replay --trace <path> --variant <variant> [--json <path>] [--verbose]")
	fmt.Fprintln(w, "  suite --manifest <path> --repeat <n> --json <path>")
	fmt.Fprintln(w, "exit codes: 0 pass, 1 assertion failure, 2 invalid input, 3 step bound, 4 tooling error")
}

func cmdReplay(args []string) int {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	tracePath := fs.String("trace", "", "path to a versioned JSON trace")
	variantName := fs.String("variant", "", "reference or a named bug variant")
	jsonPath := fs.String("json", "", "write structured output to this path")
	verbose := fs.Bool("verbose", false, "print the scheduler log")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		usage(os.Stderr)
		return 4
	}
	if *tracePath == "" || *variantName == "" {
		fmt.Fprintln(os.Stderr, "replay requires --trace and --variant")
		usage(os.Stderr)
		return 4
	}
	tr, err := trace.Load(*tracePath)
	if err != nil {
		fmt.Fprintf(os.Stdout, "result: invalid input\n%s\n", err.Error())
		writeJSON(*jsonPath, sim.Result{
			Variant: *variantName,
			Code:    2,
			Status:  "invalid_input",
			Err:     err.Error(),
		})
		return 2
	}
	v, err := variant.Parse(*variantName)
	if err != nil {
		fmt.Fprintf(os.Stdout, "trace: %s\nvariant: %s\nresult: invalid input\n%s\n", tr.ID, *variantName, err.Error())
		writeJSON(*jsonPath, sim.Result{
			TraceID: tr.ID,
			Variant: *variantName,
			Code:    2,
			Status:  "invalid_input",
			Err:     err.Error(),
		})
		return 2
	}
	res := sim.Run(tr, v, sim.Options{Verbose: *verbose})
	printHuman(res, *verbose)
	if err := writeJSON(*jsonPath, res); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 4
	}
	return res.Code
}

func printHuman(res sim.Result, verbose bool) {
	if res.TraceID != "" {
		fmt.Printf("trace: %s\n", res.TraceID)
	}
	if res.Variant != "" {
		fmt.Printf("variant: %s\n", res.Variant)
	}
	fmt.Printf("result: %s\n", humanStatus(res))
	if res.Err != "" && res.Code != 0 {
		fmt.Println(res.Err)
	}
	if res.Code == 1 {
		for _, a := range res.Assertions {
			if !a.Pass {
				fmt.Printf("%s: %s\n", a.ID, a.Reason)
			}
		}
	}
	if res.Digest != "" {
		fmt.Printf("digest: %s\n", res.Digest)
	}
	if verbose && res.Debug != "" {
		fmt.Println(strings.TrimSpace(res.Debug))
	}
}

func cmdSuite(args []string) int {
	fs := flag.NewFlagSet("suite", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	manifestPath := fs.String("manifest", "", "path to the suite manifest")
	repeat := fs.Int("repeat", 1, "fresh runs per trace and variant")
	jsonPath := fs.String("json", "", "write the machine-readable report to this path")
	if err := fs.Parse(args); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		usage(os.Stderr)
		return 4
	}
	if *manifestPath == "" || *jsonPath == "" {
		fmt.Fprintln(os.Stderr, "suite requires --manifest and --json")
		usage(os.Stderr)
		return 4
	}
	m, dir, err := suite.Load(*manifestPath)
	if err != nil {
		fmt.Fprintf(os.Stdout, "result: invalid input\n%s\n", err.Error())
		return 2
	}
	report, err := suite.Run(m, dir, strings.Join(os.Args, " "), *repeat)
	if err != nil {
		fmt.Fprintf(os.Stdout, "result: tooling error\n%s\n", err.Error())
		return 4
	}
	fmt.Printf("suite: %s\ncases: %d\nrepeat: %d\npairs: %d/%d\n",
		m.Suite, len(report.Cases), report.Repeat,
		report.PairsBehavioralAndRepeatable, report.PairsTotal)
	for _, c := range report.Cases {
		fmt.Printf("%s: counted %d/%d behavioral %d stable %t\n",
			c.ID, c.PairsCounted, report.Repeat, c.BehavioralPasses, c.DigestsStable)
	}
	if err := suite.WriteJSON(*jsonPath, report); err != nil {
		fmt.Fprintln(os.Stderr, err.Error())
		return 4
	}
	if report.PairsBehavioralAndRepeatable != report.PairsTotal {
		return 1
	}
	return 0
}

func humanStatus(res sim.Result) string {
	switch res.Code {
	case 0:
		return "pass"
	case 1:
		return "assertion failed"
	case 2:
		return "invalid input"
	case 3:
		return "step bound exceeded"
	default:
		return "tooling error"
	}
}

func writeJSON(path string, res sim.Result) error {
	if path == "" {
		return nil
	}
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return os.WriteFile(path, data, 0o644)
}
