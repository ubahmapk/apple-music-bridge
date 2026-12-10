// Command apple-music-bridge lets Bitfocus Companion control the Music app on
// this Mac. It is not affiliated with Apple.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/ubahmapk/apple-music-bridge/internal/app"
	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/music"
	"github.com/ubahmapk/apple-music-bridge/internal/tray"
)

//go:embed VERSION
var baseVersion string

// build is set by scripts/bundle.sh to the commit, so a build between releases
// reads 0.2.0+abc1234, which is still a valid semantic version.
var build string

// versionWith joins the release number and the commit, if there is one.
func versionWith(base, build string) string {
	v := strings.TrimSpace(base)
	if build != "" {
		v += "+" + build
	}
	return v
}

// version is the release number from the VERSION file, plus the commit if known.
var version = versionWith(baseVersion, build)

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

func serve(ctx context.Context, path string, noTray bool) error {
	logPath, closeLog, err := logToFile()
	if err != nil {
		return err
	}
	defer closeLog()

	b, err := app.Start(ctx, path, version)
	if err != nil {
		slog.Error("could not start", "err", err)
		if !noTray {
			tray.Alert(context.WithoutCancel(ctx), "Apple Music Bridge could not start: "+err.Error())
		}
		return err
	}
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

func rootCommand(defaultPath string) *cobra.Command {
	var path string
	var noTray bool
	run := func(cmd *cobra.Command, _ []string) error { return serve(cmd.Context(), path, noTray) }

	root := &cobra.Command{
		Use:          "apple-music-bridge",
		Short:        "Let Bitfocus Companion control the Music app on this Mac",
		Version:      version,
		Args:         cobra.NoArgs,
		SilenceUsage: true,
		RunE:         run,
	}
	root.PersistentFlags().StringVar(&path, "config", defaultPath, "settings file")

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
