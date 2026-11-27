# FL Studio backend

Tonelab controls FL Studio through a virtual MIDI port. The device script
exchanges JSON requests and replies inside MIDI SysEx messages. Request IDs
match replies to callers, including when replies arrive out of order.

Mixer volume and pan use normalized values from 0 to 1, with decibels found
by bisecting against FL's own dB reading. Sends use a separate destination
track ID; the script reads send levels with scripting API v36 or later.
Plugin discovery and parameter reads use the names and slots FL reports.
The same link carries channel rack, pattern, playlist, marker, transport
and window commands.

The backend confirms writes by reading them back from FL Studio. Undo goes
through Tonelab's own journal in `internal/agent`, which restores the old
values newest first. Shared contract tests exercise the FL protocol with a
simulated MIDI link and exercise the session fake used by demo and eval.
