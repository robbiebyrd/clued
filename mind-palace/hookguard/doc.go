// Package hookguard holds the rules behind the Claude Code hooks the plugin
// serves from the mind-palace binary. The Stop guard reads the Stop hook's
// input and blocks the assistant from stopping when its last message dodges
// ownership of a failure, defers work to a later session or asks whether to
// continue work it was already asked to do. The write guard reads a
// PreToolUse hook's input and denies file and shell writes that would
// create or change plans and stories behind mind-palace's back, naming the
// MCP tool and CLI command to use instead. The peer guard reads the same
// PreToolUse input and, without ever denying, warns an agent that another
// live agent of the repository edited the file it is about to change.
// Entrypoints (the CLI) only translate stdin and stdout; the rules live
// here.
//
// Threat model. The write guard is a tripwire: it stops an agent from
// accidentally editing the directories mind-palace manages by shell, and
// points it at the mind-palace tools. It is not a sandbox against
// deliberately obfuscated shell: ANSI-C numeric escapes such as
// $'\x70lans', glob'd or pattern cd targets, .. inside pattern words,
// heredocs inside groups piped later, scripts written to disk and run
// later, brace expansions past the cap. Those are out of scope, and the
// managed directories' integrity rests on the mind-palace tools, review and
// git history. Where the shell rules cannot follow a command they fail
// closed only when it names a managed directory (the backstop).
package hookguard
