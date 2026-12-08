// Package tray is the menu bar app.
package tray

import (
	"context"
	"log/slog"
	"os/exec"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/systray"

	"github.com/ubahmapk/apple-music-bridge/internal/app"
	"github.com/ubahmapk/apple-music-bridge/internal/config"
)

// Alert shows a message even when there is no menu, so a failed start is never
// silent.
func Alert(message string) {
	_, _ = runScript(context.Background(), app.Osascript, tellScript, message)
}

// Run shows the menu until Quit, ctx ending, or the server stopping. It must be
// called from the main goroutine.
func Run(ctx context.Context, b *app.Bridge, logPath string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var serveErr atomic.Value

	systray.Run(func() {
		m := newMenu()
		go func() {
			select {
			case <-ctx.Done():
			case err := <-b.Done:
				if err != nil {
					serveErr.Store(err)
				}
			}
			systray.Quit()
		}()
		go m.loop(ctx, b, logPath, cancel)
	}, nil)

	err, _ := serveErr.Load().(error)
	return err
}

type menu struct {
	status, playing, control, copyAddr, allowed, refused, change, doctor, openLog, quit *systray.MenuItem

	problem bool
	asking  atomic.Bool
}

func newMenu() *menu {
	m := &menu{}
	systray.SetTemplateIcon(icon(false), icon(false))
	systray.SetTooltip("Apple Music Bridge")
	info := func(title string) *systray.MenuItem {
		item := systray.AddMenuItem(title, "")
		item.Disable()
		return item
	}
	m.status = info("Starting")
	m.playing = info("Nothing playing")
	systray.AddSeparator()
	m.control = systray.AddMenuItemCheckbox("Allow remote control", "", false)
	m.copyAddr = systray.AddMenuItem("Copy bridge address", "")
	m.allowed = info("")
	m.refused = info("")
	m.change = systray.AddMenuItem("Change Companion address…", "")
	systray.AddSeparator()
	m.doctor = systray.AddMenuItem("Check setup", "")
	m.openLog = systray.AddMenuItem("Open log", "")
	m.quit = systray.AddMenuItem("Quit", "")
	return m
}

func (m *menu) refresh(b *app.Bridge) {
	snap, c := b.Server.Snapshot(), b.Store.Get()
	v := describe(snap, b.Store.Err())
	m.status.SetTitle(v.status)
	m.playing.SetTitle(v.playing)
	if v.problem != m.problem {
		m.problem = v.problem
		systray.SetTemplateIcon(icon(v.problem), icon(v.problem))
	}
	if c.AllowControl {
		m.control.Check()
	} else {
		m.control.Uncheck()
	}
	allowed := "none (this Mac only)"
	if len(c.Allow) > 0 {
		allowed = strings.Join(c.Allow, ", ")
	}
	m.allowed.SetTitle(shorten("Companion: "+allowed, 60))
	refused := "none"
	if snap.LastRefused != "" {
		refused = snap.LastRefused
	}
	m.refused.SetTitle("Last refused: " + refused)
}

func (m *menu) loop(ctx context.Context, b *app.Bridge, logPath string, quit context.CancelFunc) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	m.refresh(b)
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-m.control.ClickedCh:
			want := !b.Store.Get().AllowControl
			if err := b.Store.Update(func(c *config.Config) { c.AllowControl = want }); err != nil {
				slog.Error("could not save the control setting", "err", err)
				go Alert("The setting was not changed: " + err.Error())
			}
		case <-m.copyAddr.ClickedCh:
			cmd := exec.Command("/usr/bin/pbcopy")
			cmd.Stdin = strings.NewReader(b.Server.Snapshot().Listen)
			if err := cmd.Run(); err != nil {
				slog.Error("could not copy the address", "err", err)
			}
		case <-m.change.ClickedCh:
			go m.changeAddress(ctx, b)
		case <-m.doctor.ClickedCh:
			go Alert(app.Report(app.Doctor(ctx, b.Path, true)))
		case <-m.openLog.ClickedCh:
			if err := exec.Command("/usr/bin/open", logPath).Start(); err != nil {
				slog.Error("could not open the log", "err", err)
			}
		case <-m.quit.ClickedCh:
			slog.Info("quit chosen from the menu")
			quit()
			return
		}
		m.refresh(b)
	}
}

// changeAddress asks for the Companion address. Cancel, an empty answer or a
// bad one changes nothing.
func (m *menu) changeAddress(ctx context.Context, b *app.Bridge) {
	if !m.asking.CompareAndSwap(false, true) {
		return
	}
	defer m.asking.Store(false)

	answer, err := runScript(ctx, app.Osascript, askScript, strings.Join(b.Store.Get().Allow, ", "))
	if err != nil {
		return // cancelled
	}
	list, err := config.ParseList(answer)
	switch {
	case err != nil:
		Alert("Nothing was changed: " + err.Error())
	case len(list) == 0:
		Alert("Nothing was changed: enter at least one address.")
	default:
		if err := b.Store.Update(func(c *config.Config) { c.Allow = list }); err != nil {
			Alert("Nothing was changed: " + err.Error())
			return
		}
		slog.Info("Companion address changed from the menu", "allow", list)
	}
}
