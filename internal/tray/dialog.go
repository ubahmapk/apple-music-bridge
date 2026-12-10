package tray

import (
	"context"
	"os/exec"
	"strings"
)

// Fixed scripts. Text from the user or from errors is only ever an argument.
const askScript = `on run argv
	activate
	set answer to display dialog "Companion address (separate more than one with commas):" default answer (item 1 of argv) with title "Apple Music Bridge" buttons {"Cancel", "Save"} default button "Save" cancel button "Cancel"
	return text returned of answer
end run`

const tellScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"OK"} default button "OK"
end run`

// chooseScript takes the prompt, then the items. Cancel is an error.
const chooseScript = `on run argv
	activate
	set picked to choose from list (rest of argv) with title "Apple Music Bridge" with prompt (item 1 of argv) OK button name "Choose" cancel button name "Cancel"
	if picked is false then error number -128
	return item 1 of picked
end run`

// updateScript tells the owner what the update check found and offers the
// release page. It returns the button chosen.
const updateScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"Close", "Open release page"} default button "Close"
	return button returned of result
end run`

// installScript tells the owner a newer release can be installed. It returns
// the button chosen; Close is the default.
const installScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"Close", "Open release page", "Install update"} default button "Close"
	return button returned of result
end run`

// installConfirmScript asks once more before the bridge replaces itself. Cancel
// is the default, and an error.
const installConfirmScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"Cancel", "Install"} default button "Cancel" cancel button "Cancel"
end run`

// removeConfirmScript asks before a folder is deleted. Cancel is the default.
const removeConfirmScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"Cancel", "Delete"} default button "Cancel" cancel button "Cancel"
end run`

// confirmScript asks before anything is exposed. Cancel is the default.
const confirmScript = `on run argv
	activate
	display dialog (item 1 of argv) with title "Apple Music Bridge" buttons {"Cancel", "Allow"} default button "Cancel" cancel button "Cancel"
end run`

// These run apart from the Music script queue, so an open dialog never stalls
// polling or commands.
func runScript(ctx context.Context, osascript, script string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, osascript, append([]string{"-"}, args...)...) //nolint:gosec // osascript is set by the program; values travel as argv, never as script text
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\n"), err
}
