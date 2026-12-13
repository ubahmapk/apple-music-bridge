// Command apple-music-bridge lets Bitfocus Companion control the Music app on
// this Mac. It is not affiliated with Apple.
package main

import (
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/ubahmapk/apple-music-bridge/internal/app"
	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/tray"
	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

//go:embed VERSION
var baseVersion string

// build is set by scripts/bundle.sh to the commit. It goes in the log at startup
// and nowhere else: what the menu, the API and the update check show is the plain
// release number.
var build string

// version is the release number from the VERSION file, for example 0.2.1.
var version = strings.TrimSpace(baseVersion)

func printJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// logToFile also writes the log under ~/Library/Logs.
func logToFile() (string, func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", nil, err
	}
	path := filepath.Join(home, "Library", "Logs", "apple-music-bridge", "bridge.log")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600) //nolint:gosec // the path is built from the home directory, not from input
	if err != nil {
		return "", nil, err
	}
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(f, os.Stderr), nil)))
	return path, func() { _ = f.Close() }, nil
}

// healthyAfter is how long a bridge started by an update must keep running
// before it tells the update helper that it is working.
const healthyAfter = 5 * time.Second

// markHealthy tells the update helper that this bridge, started by an update,
// is working. It does nothing on an ordinary start.
func markHealthy(ctx context.Context, marker, nonce string) {
	if marker == "" {
		return
	}
	select {
	case <-ctx.Done():
	case <-time.After(healthyAfter):
		if err := update.MarkHealthy(marker, nonce); err != nil {
			slog.Error("could not tell the update helper that the bridge is working", "err", err)
		}
	}
}

func serve(ctx context.Context, path string, noTray bool, marker, nonce string) error {
	logPath, closeLog, err := logToFile()
	if err != nil {
		return err
	}
	defer closeLog()

	if err := update.MarkStarted(marker, nonce); err != nil {
		// Without the marker the update helper cannot see or stop this bridge, so
		// do not run: it would take the port and the rollback could not free it.
		slog.Error("could not write the update marker", "err", err)
		return fmt.Errorf("writing the update marker: %w", err)
	}
	slog.Info("starting", "version", version, "build", cmp.Or(build, "unknown"))
	b, err := app.Start(ctx, path, version)
	if err != nil {
		_ = update.MarkFailed(marker, nonce)
		slog.Error("could not start", "err", err)
		// An update Companion asked for must not leave a dialog waiting here.
		if !noTray && (marker == "" || !update.AskedRemotely(path)) {
			tray.Alert(context.WithoutCancel(ctx), "Apple Music Bridge could not start: "+err.Error())
		}
		return err
	}
	go markHealthy(ctx, marker, nonce)
	if noTray {
		return <-b.Done
	}
	if err := tray.Run(ctx, b, logPath, version); err != nil {
		// The icon is gone by now; say why instead of vanishing silently.
		slog.Error("bridge stopped", "err", err)
		tray.Alert(context.WithoutCancel(ctx), "Apple Music Bridge stopped: "+err.Error())
		return err
	}
	return nil
}

// editAllow adds or removes one address. Doing it twice changes nothing.
func editAllow(path, arg string, add bool) error {
	addr, err := config.ParseAddr(arg)
	if err != nil {
		return err
	}
	store, err := config.Open(path)
	if err != nil {
		return err
	}
	changed := slices.Contains(store.Get().Allow, addr.String()) != add
	if changed {
		err = store.Update(func(c *config.Config) {
			if add {
				c.Allow = append(c.Allow, addr.String())
			} else {
				c.Allow = slices.DeleteFunc(c.Allow, func(a string) bool { return a == addr.String() })
			}
		})
		if err != nil {
			return err
		}
	}
	return printJSON(map[string]any{"changed": changed, "allow": store.Get().Allow})
}

// listenCommand sets the one address the bridge listens on.
func listenCommand(path *string) *cobra.Command {
	var port int
	var yes, thisMac bool
	cmd := &cobra.Command{
		Use:   "listen [<ip>]",
		Short: "Set the address the bridge listens on (an address of this Mac)",
		Long: "Set the one address the bridge listens on. Use an IP address of this Mac, or --this-mac-only.\n" +
			"A running bridge moves to it at once; the output says whether it did.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ip := app.ThisMacOnly()
			switch {
			case thisMac && len(args) > 0:
				return errors.New("give an address or --this-mac-only, not both")
			case !thisMac && len(args) == 0:
				return errors.New("give an address of this Mac, or --this-mac-only")
			case !thisMac:
				ip = args[0]
			}
			res, err := app.SetListen(cmd.Context(), *path, ip, port, yes)
			if err != nil {
				return err
			}
			if err := printJSON(res); err != nil {
				return err
			}
			if res.Bound == "false" {
				return errors.New("the new address is saved, but the bridge is not answering on it yet; it keeps trying every 10 seconds, see its log")
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&port, "port", 0, "port (default: keep the current one)")
	cmd.Flags().BoolVar(&yes, "yes", false, "confirm letting other computers on the network reach the bridge")
	cmd.Flags().BoolVar(&thisMac, "this-mac-only", false, "listen on this Mac only (127.0.0.1)")
	return cmd
}

// updateCommand checks for a newer release. Installing is done from the menu,
// where the owner can see and confirm it.
func updateCommand() *cobra.Command {
	return &cobra.Command{
		Use: "update", Short: "Check for a newer release, as JSON (install it from the menu)", Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			r, err := update.Check(cmd.Context(), update.NewClient(), update.API, version)
			if err != nil {
				return err
			}
			keys, _ := update.TrustedKeys()
			return printJSON(map[string]any{
				"current": r.Current, "latest": r.Latest, "newer": r.Newer,
				"installable": r.Installable() && len(keys) > 0, "page": r.URL, "message": r.Message(),
			})
		},
	}
}

// watchdogCommand is run by the bridge itself, never by a person: it starts the
// new version after an update and puts the old one back if the new one fails.
func watchdogCommand(path *string) *cobra.Command {
	var w update.Watchdog
	var pid string
	timeout := update.NewWatchdog().Timeout
	cmd := &cobra.Command{
		Use: "update-watchdog", Hidden: true, Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if _, closeLog, err := logToFile(); err == nil {
				defer closeLog()
			}
			n, err := strconv.Atoi(pid)
			if err != nil {
				return err
			}
			d := update.NewWatchdog()
			d.App, d.Previous, d.StageDir, d.Marker, d.Nonce, d.Outcome = w.App, w.Previous, w.StageDir, w.Marker, w.Nonce, w.Outcome
			d.From, d.To, d.WaitPID, d.Config, d.Timeout = w.From, w.To, n, *path, timeout
			// A logout or shutdown signal must not stop the helper half way, or
			// the swap would be left unfinished; it only ends when it has settled.
			return d.Run(context.WithoutCancel(cmd.Context()))
		},
	}
	f := cmd.Flags()
	f.StringVar(&w.App, "app", "", "the app's path")
	f.StringVar(&w.Previous, "previous", "", "where the old app waits")
	f.StringVar(&w.StageDir, "stage", "", "the staging folder")
	f.StringVar(&w.Marker, "marker", "", "the marker file")
	f.StringVar(&w.Nonce, "nonce", "", "this attempt's one-time word")
	f.StringVar(&w.Outcome, "outcome", "", "the result file")
	f.StringVar(&w.From, "from", "", "the old version")
	f.StringVar(&w.To, "to", "", "the new version")
	f.StringVar(&pid, "wait-pid", "0", "the old bridge's process id")
	f.DurationVar(&timeout, "timeout", timeout, "how long the new bridge has to start working")
	return cmd
}

func rootCommand(defaultPath string) *cobra.Command {
	var path, marker, nonce string
	var noTray bool
	run := func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), path, noTray, marker, nonce) }

	root := &cobra.Command{
		Use:          "apple-music-bridge",
		Short:        "Let Bitfocus Companion control the Music app on this Mac",
		Version:      version,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         run,
	}
	root.PersistentFlags().StringVar(&path, "config", defaultPath, "settings file")
	// Set only by the update helper when it starts the new version.
	root.PersistentFlags().StringVar(&marker, "update-marker", "", "")
	root.PersistentFlags().StringVar(&nonce, "update-nonce", "", "")
	_ = root.PersistentFlags().MarkHidden("update-marker")
	_ = root.PersistentFlags().MarkHidden("update-nonce")

	serveCmd := &cobra.Command{Use: "serve", Short: "Run the bridge", Args: cobra.NoArgs, RunE: run}
	serveCmd.Flags().BoolVar(&noTray, "no-tray", false, "run without the menu bar icon")

	root.AddCommand(serveCmd,
		&cobra.Command{
			Use: "status", Short: "Print what Music is doing, as JSON", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				st, err := music.New(app.Osascript).Status(cmd.Context())
				if err != nil {
					return err
				}
				return printJSON(st)
			},
		},
		&cobra.Command{
			Use: "doctor", Short: "Check the setup, as JSON", Args: cobra.NoArgs,
			RunE: func(cmd *cobra.Command, _ []string) error {
				checks := app.Doctor(cmd.Context(), path, false)
				if err := printJSON(checks); err != nil {
					return err
				}
				if slices.ContainsFunc(checks, func(c app.Check) bool { return !c.OK }) {
					return errors.New("some checks failed")
				}
				return nil
			},
		},
		&cobra.Command{
			Use: "allow <ip>", Short: "Allow a Companion address", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return editAllow(path, args[0], true) },
		},
		&cobra.Command{
			Use: "deny <ip>", Short: "Remove a Companion address", Args: cobra.ExactArgs(1),
			RunE: func(_ *cobra.Command, args []string) error { return editAllow(path, args[0], false) },
		},
		listenCommand(&path),
		updateCommand(),
		watchdogCommand(&path),
	)
	return root
}

func main() {
	defaultPath, err := config.DefaultPath()
	if err != nil {
		slog.Error("no settings directory", "err", err)
		os.Exit(1)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := rootCommand(defaultPath).ExecuteContext(ctx); err != nil {
		os.Exit(1)
	}
}
