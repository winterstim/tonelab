package agent

import "context"

func (o *Orchestrator) executeCalls(ctx context.Context, conversation []message, reply message, progress *Response) ([]message, bool) {
	conversation = append(conversation, reply)
	for _, call := range reply.ToolCalls {
		// Checked between calls rather than during one: a half-sent MIDI
		// command is worse than one more command.
		if cancelled(ctx) {
			return conversation, true
		}

		result, applied, planned, stepDAWCalls := o.execute(ctx, call)
		conversation = append(conversation, result)
		st := describe(call, result)
		st.DAWCalls = stepDAWCalls
		progress.Steps = append(progress.Steps, st)
		progress.DAWCalls += stepDAWCalls
		progress.Changed = append(progress.Changed, applied...)
		if planned != nil {
			planned.Tool = call.Function.Name
			planned.Arguments = call.Function.Arguments
			progress.Plan = append(progress.Plan, *planned)
		}
	}
	return conversation, false
}
