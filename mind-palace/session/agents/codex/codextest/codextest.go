// Package codextest has what the tests of several packages need of Codex's
// rollouts.
package codextest

import "fmt"

// SecretLines are lines of a session in /w, each of which says that something of
// it was in /secret, or in a folder that cannot be told. All that capture and
// storage of the lines has to take them for that, so each tests it with them.
var SecretLines = map[string]string{
	"turn_context":        turn("/secret"),
	"session_meta":        `{"type":"session_meta","payload":{"id":"x","cwd":"/secret"}}` + "\n",
	"command end":         `{"type":"event_msg","payload":{"type":"exec_command_end","call_id":"c","command":["cat","x"],"cwd":"/secret","exit_code":0}}` + "\n",
	"item":                `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c","command":["cat","x"],"cwd":"/secret","status":"completed"}}}` + "\n",
	"item, address":       `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c","command":["cat","x"],"cwd":"file:///secret","status":"completed"}}}` + "\n",
	"workdir":             `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"/secret\"}"}}` + "\n",
	"workdir, address":    `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"file:///secret\"}"}}` + "\n",
	"local shell":         `{"type":"response_item","payload":{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["cat","x"],"working_directory":"/secret"}}}` + "\n",
	"relative workdir":    `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"../secret\"}"}}` + "\n",
	"relative, below":     `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"./a/../../secret/sub/.\"}"}}` + "\n",
	"relative shell":      `{"type":"response_item","payload":{"type":"local_shell_call","call_id":"c","status":"completed","action":{"type":"exec","command":["cat","x"],"working_directory":"../secret"}}}` + "\n",
	"relative cwd":        `{"type":"event_msg","payload":{"type":"exec_command_end","call_id":"c","command":["cat","x"],"cwd":"../secret","exit_code":0}}` + "\n",
	"relative item":       `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","id":"c","command":["cat","x"],"cwd":"../secret","status":"completed"}}}` + "\n",
	"unknown environment": `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"sub\",\"environment_id\":\"other\"}"}}` + "\n",
	"environment alone":   `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"environment_id\":\"other\"}"}}` + "\n",
	"thread settings":     `{"type":"event_msg","payload":{"type":"thread_settings_applied","thread_id":"x","thread_settings":{"model":"m","cwd":"/secret"}}}` + "\n",
	"world state":         `{"type":"world_state","payload":{"full":true,"state":{"environments":{"environments":{"local":{"cwd":"/w"},"other":{"cwd":"/secret","status":"available"}}}}}}` + "\n",
	"after a turn":        turn("/") + `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"secret\"}"}}` + "\n",
	"address, turn":       turn("file:///a%20b") + `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"workdir\":\"../secret\"}"}}` + "\n",
	"address, host":       `{"type":"event_msg","payload":{"type":"exec_command_end","call_id":"c","command":["cat","x"],"cwd":"file://localhost/s%65cret"}}` + "\n",
	"escaped key":         `{"type":"event_msg","payload":{"type":"exec_command_end","call_id":"c","command":["cat","x"],"\u0063wd":"/secret"}}` + "\n",
	"escaped argument":    `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","call_id":"c","arguments":"{\"cmd\":\"cat x\",\"\\u0077orkdir\":\"/secret\"}"}}` + "\n",
	"undecodable address": `{"type":"event_msg","payload":{"type":"exec_command_end","call_id":"c","command":["cat","x"],"cwd":"file://%zz"}}` + "\n",
}

func turn(cwd string) string {
	return fmt.Sprintf(`{"timestamp":"2026-12-23T10:00:00Z","type":"turn_context","payload":{"cwd":%q,"model":"m"}}`+"\n", cwd)
}
