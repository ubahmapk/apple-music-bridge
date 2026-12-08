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

// These run apart from the Music script queue, so an open dialog never stalls
// polling or commands.
func runScript(ctx context.Context, osascript, script, arg string) (string, error) {
	cmd := exec.CommandContext(ctx, osascript, "-", arg)
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.Output()
	return strings.TrimRight(string(out), "\n"), err
}
