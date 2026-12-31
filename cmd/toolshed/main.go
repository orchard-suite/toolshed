// Command toolshed is Toolshed: the hub that knows what each machine
// holds for its agents and how it stands against the estate's shed.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/orchard-suite/platformkit/v3/telemetry"

	"github.com/orchard-suite/toolshed/internal/app"
	"github.com/orchard-suite/toolshed/internal/gate"
	"github.com/orchard-suite/toolshed/internal/ports/cosign"
	"github.com/orchard-suite/toolshed/internal/shed"
)

// version is set at build time.
var version = "dev"

const usage = `toolshed <command>

  serve                     run the hub: the machine door on :8081
  migrate                   bring the database up to date, then exit
  token <name> <role>       make a service token (role viewer, admin,
                            or decider) and the TOOLSHED_TOKENS line that
                            admits it
  shed check <file> [--hub <address>]
                            check a shed file, naming every issue, and
                            warning of a command a laptop's system cannot
                            start, which fails nothing; with a
                            Vantage hub, also that it holds every layer,
                            persona, and template the file names. Reads
                            with VANTAGE_TOKEN
  shed chart <address>      print the hub's org chart as the chart file a
                            shed names
  shed verify <file>        check the signature of every admitted release
                            whose tool names its signer; needs cosign
  intune plan <file>        say what Intune would change to hold the
                            shed's laptop packs, and change nothing
  intune apply <file>       make Intune hold them (ORC-0078); signs in
                            with GRAPH_TOKEN or the workload identity
  list build <file> <laid> <out>
                            make the list Tender keeps machines by from
                            a shed file and a folder its tools' files are
                            laid in, <kind>/<name>/<version>/
  list sign <out> --public <pem> (--vault-key <address> | --key-file <pem>)
                            sign it with the estate's key; a vault is
                            signed in to with VAULT_TOKEN or the workload
                            identity
  list push <out> <ref>     put it and its files in the estate's registry
  version                   print the version
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "version":
		fmt.Fprintln(stdout, version)
		return 0
	case "token":
		if len(args) != 3 {
			fmt.Fprint(stderr, usage)
			return 2
		}
		token, line, err := gate.Mint(args[1], args[2])
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		fmt.Fprintf(stdout, "token, shown once: %s\nadd to TOOLSHED_TOKENS: %s\n", token, line)
		return 0
	case "shed":
		if len(args) == 3 && args[1] == "check" {
			return checkShed(args[2], "", stdout, stderr)
		}
		if len(args) == 5 && args[1] == "check" && args[3] == "--hub" {
			return checkShed(args[2], args[4], stdout, stderr)
		}
		if len(args) == 3 && args[1] == "chart" {
			return printChart(args[2], stdout, stderr)
		}
		if len(args) == 3 && args[1] == "verify" {
			return verifyShed(args[2], cosign.Command{}, stdout, stderr)
		}
		fmt.Fprint(stderr, usage)
		return 2
	case "intune":
		if len(args) != 3 || (args[1] != "plan" && args[1] != "apply") {
			fmt.Fprint(stderr, usage)
			return 2
		}
		return intuneCommand(args[1], args[2], stdout, stderr)
	case "list":
		return listCommand(args[1:], stdout, stderr)
	case "serve", "migrate":
		return service(args[0], stderr)
	}
	fmt.Fprint(stderr, usage)
	return 2
}

func checkShed(path, hub string, stdout, stderr io.Writer) int {
	s := loadShed(path, stderr)
	if s == nil {
		return 1
	}
	if hub != "" {
		k, err := known(hub)
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 1
		}
		if inv := s.Unknown(k); len(inv) > 0 {
			name(path, inv, stderr)
			return 1
		}
	}
	warn(path, s, stderr)
	fmt.Fprintf(stdout, "%s: %d tools, %d packs, %d marketplaces, %s\n", path, len(s.Tools), len(s.Packs), len(s.Marketplaces), s.Digest)
	return 0
}

// verifyShed checks the signature of every admitted release whose tool
// names its signer. It fails when any is not proven.
func verifyShed(path string, v shed.Verifier, stdout, stderr io.Writer) int {
	s := loadShed(path, stderr)
	if s == nil {
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	status, proofs := 0, s.Prove(ctx, v)
	for _, p := range proofs {
		if p.Err != nil {
			status = 1
			fmt.Fprintf(stderr, "refused  %s %s: %v\n", p.Tool.ID(), p.Tool.Version, p.Err)
			continue
		}
		fmt.Fprintf(stdout, "admitted %s %s: %s, signed by %s\n", p.Tool.ID(), p.Tool.Version, p.Digest, p.Release.Signer)
	}
	fmt.Fprintf(stdout, "%s: %d of %d tools name a signer\n", path, len(proofs), len(s.Tools))
	return status
}

// loadShed reads and checks a shed file and its pins file, naming every
// issue on stderr; nil when it is not valid.
func loadShed(path string, stderr io.Writer) *shed.Shed {
	s, _, err := shed.ParseFile(path)
	var inv shed.Invalid
	if errors.As(err, &inv) {
		name(path, inv, stderr)
		return nil
	}
	if err != nil {
		fmt.Fprintln(stderr, err)
		return nil
	}
	return s
}

func name(path string, inv shed.Invalid, stderr io.Writer) {
	for _, is := range inv {
		fmt.Fprintf(stderr, "%s: %s: %s\n", path, is.Path, is.Message)
	}
}

// warn names what a valid shed holds that will not work on a laptop.
func warn(path string, s *shed.Shed, stderr io.Writer) {
	for _, is := range s.Warnings() {
		fmt.Fprintf(stderr, "warning: %s: %s: %s\n", path, is.Path, is.Message)
	}
}

func service(role string, stderr io.Writer) int {
	settings, err := app.Load(os.Getenv)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	log := telemetry.NewLogger(os.Stdout, "toolshed", version, telemetry.ParseLevel(settings.LogLevel))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	shutdown, err := telemetry.Setup(ctx, "toolshed", version)
	if err != nil {
		log.Error("telemetry.failed", "component", "app", "error", err.Error())
		return 1
	}
	defer shutdown(context.Background())
	store, err := app.OpenStore(settings)
	if err != nil {
		log.Error("store.failed", "component", "app", "error", err.Error())
		return 1
	}
	defer store.Close()
	n, err := store.Migrate(ctx)
	if err != nil {
		log.Error("migrate.failed", "component", "store", "error", err.Error())
		return 1
	}
	log.Info("migrate.done", "component", "store", "applied", n)
	if role == "migrate" {
		return 0
	}
	a, err := app.New(settings, version, log, store)
	if err != nil {
		log.Error("start.failed", "component", "app", "error", err.Error())
		return 2
	}
	if err := a.Serve(ctx); err != nil && !errors.Is(err, context.Canceled) {
		log.Error("serve.failed", "component", "app", "error", err.Error())
		return 1
	}
	return 0
}
