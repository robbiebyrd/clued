package cli

import (
	"context"

	"github.com/robbiebyrd/clued/mind-palace/agenthook"
	"github.com/robbiebyrd/clued/mind-palace/agenthook/adapters"
)

// listenCloudSettings tells of the settings that Clued Cloud gives the repository of the event:
// what of them lets more leave this machine, which folders are captured again, the guidance for
// the agent, and the question about a checkout whose project is not from its git origin. What
// is told to whom at which event, and what this machine records of it, is decided by
// repocall.Process.Tell. Keep records it, once the reply was written and not before: until the
// user can have read it, nothing of it may apply. A problem is a line in hook.log and no failure of the
// listener, since that would drop what the user has to be told.
func (a *App) listenCloudSettings(ctx context.Context, ev *agenthook.Event) (agenthook.Response, error) {
	agent, ok := adapters.Default()[ev.Agent]
	if !ok {
		return agenthook.Response{}, nil
	}
	told := a.proc.Tell(ctx, ev, agent.Capabilities())
	return agenthook.Response{
		Context: told.Context(), UserMessage: told.Message(),
		AfterReply: func(ctx context.Context) { a.proc.Keep(ctx, told) },
	}, nil
}
