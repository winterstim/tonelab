# FL Studio backend

Tonelab controls FL Studio through a virtual MIDI port. The device script
exchanges JSON requests and replies inside MIDI SysEx messages. Request IDs
match replies to callers, including when replies arrive out of order.

Mixer volume and pan use normalized values from 0 to 1, and mute and solo
use booleans. Sends use a separate destination track ID. The script reads
send levels with scripting API v36 or later. Plugin discovery and parameter
reads use the names and slots reported by FL Studio.

The backend confirms writes by querying FL Studio. Undo uses FL Studio's
native undo history. Shared contract tests exercise the FL protocol with a
simulated MIDI link and exercise the session fake used by demo and eval.
