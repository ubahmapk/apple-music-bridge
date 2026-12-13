// Package tray is the menu bar app.
package tray

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"fyne.io/systray"

	"github.com/ubahmapk/apple-music-bridge/internal/app"
	"github.com/ubahmapk/apple-music-bridge/internal/config"
	"github.com/ubahmapk/apple-music-bridge/internal/login"
	"github.com/ubahmapk/apple-music-bridge/internal/update"
)

// Alert shows a message even when there is no menu, so a failed start is never
// silent.
func Alert(ctx context.Context, message string) {
	_, _ = runScript(ctx, app.Osascript, tellScript, message)
}

// Run shows the menu until Quit, ctx ending, or the server stopping. It must be
// called from the main goroutine.
func Run(ctx context.Context, b *app.Bridge, logPath, version string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var serveErr atomic.Value
	var remote atomic.Pointer[update.Remote]

	systray.Run(func() {
		m := newMenu(version)
		m.remote = &update.Remote{
			Apply: update.Apply{App: m.bundle, Config: b.Path, From: version, Hold: b.Server.HoldCommands},
			Guard: &m.guard,
			Check: func(ctx context.Context) (update.Result, error) {
				return update.Check(ctx, update.NewClient(), update.API, version)
			},
			New: update.NewInstaller,
			Report: func(st update.Status) {
				b.Server.ReportUpdate(st)
				if st.Stage == "failed" {
					m.showKept() // a half-finished install leaves a folder behind
				}
			},
			Quit:  cancel,
			Flush: time.Second,
		}
		remote.Store(m.remote)
		b.Server.SetUpdater(func() (string, error) { return m.remote.Start(ctx) })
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
		go m.reportUpdate(ctx, b)
	}, nil)

	cancel()
	if r := remote.Load(); r != nil {
		r.Wait() // an install in progress finishes or cleans up
	}
	err, _ := serveErr.Load().(error)
	return err
}

type menu struct {
	status, playing, control, remoteOK, copyAddr, listening, network, allowed, refused, change, atLogin, doctor, openLog, update, kept, quit *systray.MenuItem

	// version is this build, as shown in the menu and compared by the update check.
	version string
	// bundle is the app folder, or empty when not running from the app.
	bundle  string
	problem bool
	asking  atomic.Bool

	guard  update.Guard // one install at a time, from here or from Companion
	remote *update.Remote
}

func newMenu(version string) *menu {
	m := &menu{version: version}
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
	m.control = systray.AddMenuItemCheckbox("Allow remote control", "Untick to let Companion see what is playing but refuse every command.", false)
	m.remoteOK = systray.AddMenuItemCheckbox("Allow Companion to install updates", "Off unless you tick it. Companion can then install a newer signed release and restart the bridge.", false)
	m.copyAddr = systray.AddMenuItem("Copy bridge address", "Copies the address and port to paste into the module's settings in Companion.")
	m.listening = info("")
	m.network = systray.AddMenuItem("Network address…", "Choose the one address of this Mac that other computers use to reach the bridge, or this Mac only.")
	m.allowed = info("")
	m.refused = info("")
	m.change = systray.AddMenuItem("Change Companion address…", "The computers allowed to send commands. Companion's address goes here.")
	systray.AddSeparator()
	m.atLogin = systray.AddMenuItemCheckbox("Start at login", "Opens the bridge when you log in to this Mac.", login.Enabled())
	if exe, err := os.Executable(); err == nil {
		m.bundle, _ = login.BundlePath(exe)
	}
	if update.InStage(m.bundle) {
		// This is the old copy kept after an update, which will be deleted. Do
		// not point Start at login or an update at it.
		m.bundle = ""
	}
	if m.bundle == "" {
		m.atLogin.SetTitle("Start at login (only from the app)")
		m.atLogin.Disable()
	} else if changed, err := login.Refresh(m.bundle); err != nil {
		slog.Error("could not update the start-at-login file", "err", err)
	} else if changed {
		slog.Info("start at login now points at this copy of the app", "app", m.bundle)
	}
	m.doctor = systray.AddMenuItem("Check setup", "Checks the settings file, that Music answers, and which computers are allowed, and shows the result.")
	m.openLog = systray.AddMenuItem("Open log", "Opens the bridge's log file.")
	systray.AddSeparator()
	m.update = systray.AddMenuItem("Check for update…", "Asks GitHub for the latest release. Nothing is sent about this Mac.")
	info("Version " + version)
	m.kept = systray.AddMenuItem("An update did not finish. Remove the kept version…", "A folder from an unfinished update is next to the app. Choose this to delete it so updates work again.")
	m.kept.Hide()
	m.quit = systray.AddMenuItem("Quit", "Stops the bridge. Companion can no longer reach this Mac.")
	return m
}

func (m *menu) refresh(b *app.Bridge) {
	snap, c := b.Server.Snapshot(), b.Store.Get()
	live, saved, listenProblem := b.Listening()
	m.listening.SetTitle(listeningLine(live, saved))
	v := describe(snap, b.Store.Err(), listenProblem)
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
	if login.Enabled() {
		m.atLogin.Check()
	} else {
		m.atLogin.Uncheck()
	}
	if c.AllowRemoteUpdate {
		m.remoteOK.Check()
	} else {
		m.remoteOK.Uncheck()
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
				go Alert(ctx, "The setting was not changed: "+err.Error())
			}
		case <-m.remoteOK.ClickedCh:
			go m.toggleRemoteUpdate(ctx, b)
		case <-m.copyAddr.ClickedCh:
			cmd := exec.CommandContext(ctx, "/usr/bin/pbcopy")
			cmd.Stdin = strings.NewReader(b.Server.Snapshot().Listen)
			if err := cmd.Run(); err != nil {
				slog.Error("could not copy the address", "err", err)
			}
		case <-m.network.ClickedCh:
			go m.changeNetwork(ctx, b)
		case <-m.change.ClickedCh:
			go m.changeAddress(ctx, b)
		case <-m.atLogin.ClickedCh:
			var err error
			if login.Enabled() {
				err = login.Disable()
			} else {
				err = login.Enable(m.bundle)
			}
			if err != nil {
				slog.Error("could not change start at login", "err", err)
				go Alert(ctx, "Start at login was not changed: "+err.Error())
			} else {
				slog.Info("start at login changed", "on", login.Enabled())
			}
		case <-m.doctor.ClickedCh:
			go Alert(ctx, app.Report(app.Doctor(ctx, b.Path, true)))
		case <-m.openLog.ClickedCh:
			open := exec.CommandContext(ctx, "/usr/bin/open", logPath) //nolint:gosec // logPath is built by the program and no shell is involved
			if err := open.Start(); err != nil {
				slog.Error("could not open the log", "err", err)
			}
		case <-m.kept.ClickedCh:
			go m.clearKept(ctx)
		case <-m.update.ClickedCh:
			go m.checkUpdate(ctx, b.Path, quit)
		case <-m.quit.ClickedCh:
			slog.Info("quit chosen from the menu")
			quit()
			return
		}
		m.refresh(b)
	}
}

// checkUpdate asks GitHub for the latest release, only because the owner chose
// to, and tells them the result. If a newer release can be installed it offers
// to, and installs it only after a second confirmation.
func (m *menu) checkUpdate(ctx context.Context, configPath string, quit context.CancelFunc) {
	if !m.asking.CompareAndSwap(false, true) {
		return
	}
	defer m.asking.Store(false)

	r, err := update.Check(ctx, update.NewClient(), update.API, m.version)
	if err != nil {
		slog.Warn("update check failed", "err", err)
		Alert(ctx, "Could not check for updates: "+err.Error())
		return
	}
	slog.Info("update check", "current", r.Current, "latest", r.Latest, "newer", r.Newer)
	if !r.Offer() {
		Alert(ctx, r.Message())
		return
	}
	in, keyErr := update.NewInstaller() // fails when this build has no update key
	if r.Installable() && m.bundle != "" && keyErr == nil {
		out, err := runScript(ctx, app.Osascript, installScript, r.Message())
		switch {
		case err != nil:
			return
		case out == "Install update":
			m.install(ctx, in, r, configPath, quit)
			return
		case out == "Open release page":
			openPage(ctx, r.URL)
		}
		return
	}
	if out, err := runScript(ctx, app.Osascript, updateScript, r.Message()); err == nil && out == "Open release page" {
		openPage(ctx, r.URL)
	}
}

func openPage(ctx context.Context, url string) {
	open := exec.CommandContext(ctx, "/usr/bin/open", url) //nolint:gosec // url is this project's releases page and no shell is involved
	if err := open.Start(); err != nil {
		slog.Error("could not open the release page", "err", err)
	}
}

// install downloads and checks the release, swaps it in, and quits so the update
// helper can start the new version. It asks once more first, because the bridge
// restarts and Companion loses this Mac for a short time.
func (m *menu) install(ctx context.Context, in *update.Installer, r update.Result, configPath string, quit context.CancelFunc) {
	prompt := "Install version " + r.Version + "?\n\nThe bridge will restart, so Companion cannot reach this Mac for about half a minute. Music keeps playing.\n\nIf the new version does not start, the bridge goes back to this one by itself."
	if _, err := runScript(ctx, app.Osascript, installConfirmScript, prompt); err != nil {
		return // Cancel
	}
	done, ok := m.guard.Begin()
	if !ok {
		Alert(ctx, "An update is already being installed.")
		return
	}
	defer done()
	m.update.SetTitle("Installing update…")
	m.update.Disable()
	defer func() {
		m.update.SetTitle("Check for update…")
		m.update.Enable()
	}()
	// Chosen here, so the result is told here and not to Companion.
	_ = os.Remove(update.PathsFor(configPath).Remote)
	err := update.Apply{App: m.bundle, Config: configPath, From: m.version}.Run(ctx, in, r)
	var half *update.HalfDone
	switch {
	case errors.As(err, &half):
		slog.Error("update half installed", "err", err)
		Alert(ctx, "The update could not be finished and could not be undone either. The new version is installed but was not checked. The old version is in the folder .apple-music-bridge-update next to the app. Quit and open the app again to see if it works. "+err.Error())
	case err != nil:
		slog.Error("update not installed", "err", err)
		Alert(ctx, "The update was not installed. Nothing was changed. "+err.Error())
	default:
		slog.Info("update installed, restarting", "from", m.version, "to", r.Version)
		quit()
	}
}

// toggleRemoteUpdate is the only way to change whether Companion may install
// updates. Turning it on asks first, because nobody may be at this Mac when an
// update runs.
func (m *menu) toggleRemoteUpdate(ctx context.Context, b *app.Bridge) {
	if !m.asking.CompareAndSwap(false, true) {
		return
	}
	defer m.asking.Store(false)

	want := !b.Store.Get().AllowRemoteUpdate
	if want {
		text := "Companion will be able to install a newer release of the bridge and restart it, without anyone at this Mac.\n\nIf macOS blocks the change or drops the permission to control Music, someone has to come to this Mac to fix it. Anyone at an allowed address can ask, because the connection has no password."
		if _, err := runScript(ctx, app.Osascript, confirmScript, text); err != nil {
			return // cancelled
		}
	}
	if err := b.Store.Update(func(c *config.Config) { c.AllowRemoteUpdate = want }); err != nil {
		slog.Error("could not save the update setting", "err", err)
		Alert(ctx, "The setting was not changed: "+err.Error())
		return
	}
	slog.Info("remote updates changed from the menu", "allowed", want)
}

// reportUpdate tells how the last update went, once, and shows a menu line if
// an update was left unfinished. An update Companion asked for is reported to
// Companion, with no dialog that would wait for someone at this Mac.
func (m *menu) reportUpdate(ctx context.Context, b *app.Bridge) {
	configPath := b.Path
	report := func() {
		remote := update.AskedRemotely(configPath)
		o, ok := update.ReadOutcome(update.PathsFor(configPath).Outcome)
		if !ok {
			return
		}
		slog.Info("last update", "result", o.Result, "from", o.From, "to", o.To)
		switch {
		case remote:
			b.Server.ReportUpdate(update.Finished(configPath, o))
		case o.Result == "rolled_back":
			Alert(ctx, "The update to version "+o.To+" did not work, so the bridge went back to version "+o.From+". "+o.Reason+". Details are in the log.")
		case o.Result == "updated":
			Alert(ctx, "The bridge was updated from version "+o.From+" to version "+o.To+".")
		}
	}
	report()
	if m.bundle == "" {
		return
	}
	// A good update is recorded a few seconds after this bridge starts, once it
	// has reported it is working, so look again shortly.
	select {
	case <-ctx.Done():
		return
	case <-time.After(30 * time.Second):
	}
	report()
	// Wait: right after an update the helper is still tidying up.
	select {
	case <-ctx.Done():
		return
	case <-time.After(90 * time.Second):
	}
	m.showKept()
}

// showKept shows the menu line for an update that never finished.
func (m *menu) showKept() {
	if prev, ok := update.Leftover(m.bundle); ok {
		slog.Warn("a previous version of the app was kept", "where", prev)
		m.kept.Show()
	}
}

// clearKept deletes the folder of an update that did not finish, after the owner
// confirms. Until it is gone no new update is started.
func (m *menu) clearKept(ctx context.Context) {
	if m.bundle == "" {
		return
	}
	prompt := "Delete the folder of the unfinished update?\n\nIt holds a copy of the previous version of this app. The app you are running stays."
	if _, err := runScript(ctx, app.Osascript, removeConfirmScript, prompt); err != nil {
		return // Cancel
	}
	done, ok := m.guard.Begin() // never delete what an install is using
	if !ok {
		Alert(ctx, "An update is being installed. Try again afterwards.")
		return
	}
	defer done()
	if err := update.Clear(m.bundle); err != nil {
		slog.Error("could not remove the unfinished update", "err", err)
		Alert(ctx, "The folder could not be removed: "+err.Error())
		return
	}
	m.kept.Hide()
}

// changeNetwork lets the owner pick the one address the bridge listens on. A
// network address needs a confirmation first, and nothing is saved unless the
// bridge could really listen there.
func (m *menu) changeNetwork(ctx context.Context, b *app.Bridge) {
	if !m.asking.CompareAndSwap(false, true) {
		return
	}
	defer m.asking.Store(false)

	live, _, _ := b.Listening()
	ap, err := config.ParseListen(live)
	if err != nil {
		Alert(ctx, "Nothing was changed: "+err.Error())
		return
	}
	port := strconv.Itoa(int(ap.Port()))
	list := choices(config.Candidates(), port)
	prompt := "Where should the bridge listen?"
	if len(list) == 1 {
		prompt += "\n\nNo network address was found on this Mac, so only \"" + thisMac + "\" is available."
	}
	args := []string{prompt}
	for _, c := range list {
		args = append(args, c.label)
	}
	picked, err := runScript(ctx, app.Osascript, chooseScript, args...)
	if err != nil {
		return // cancelled
	}
	i := slices.IndexFunc(list, func(c choice) bool { return c.label == picked })
	if i < 0 {
		return
	}
	pick := list[i]
	toNetwork := i > 0
	noCompanion := len(b.Store.Get().Allow) == 0
	if toNetwork {
		text := "Other computers on this network will be able to reach the bridge at " + pick.addr +
			". Only addresses in the Companion list can send commands. The connection is not encrypted."
		if noCompanion {
			text += "\n\nNo Companion address is allowed yet, so nobody can connect until you add one."
		}
		if _, err := runScript(ctx, app.Osascript, confirmScript, text); err != nil {
			return // cancelled
		}
	}
	if err := b.ChangeListen(pick.addr); err != nil {
		slog.Error("could not change the address", "err", err)
		Alert(ctx, "Nothing was changed: "+err.Error())
		return
	}
	slog.Info("address changed from the menu", "listen", pick.addr)
	if !toNetwork {
		Alert(ctx, "The bridge now listens on this Mac only.")
		return
	}
	Alert(ctx, "The bridge now listens on "+pick.addr+". In Companion, enter "+
		strings.TrimSuffix(pick.addr, ":"+port)+" as the Mac address, and "+port+" as the port.")
	if noCompanion {
		m.asking.Store(false)
		m.changeAddress(ctx, b)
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
		Alert(ctx, "Nothing was changed: "+err.Error())
	case len(list) == 0:
		Alert(ctx, "Nothing was changed: enter at least one address.")
	default:
		if err := b.Store.Update(func(c *config.Config) { c.Allow = list }); err != nil {
			Alert(ctx, "Nothing was changed: "+err.Error())
			return
		}
		slog.Info("Companion address changed from the menu", "allow", list)
	}
}
