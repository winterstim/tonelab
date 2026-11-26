# Security

Tonelab stores API keys for your configured model endpoint and optional web search provider in your local macOS user config file (`~/Library/Application Support/tonelab/config.json`) with owner-only permissions. Keys are never sent to the frontend window or written to logs.

The agent can only reach FL Studio through the closed command allowlist in `internal/daw/flstudio/device_Tonelab.py` over the local `Tonelab` CoreMIDI virtual port: mixer parameters, track routing, loaded plugin parameters, transport play/stop, and FL Studio's native undo. Operations that delete tracks, close FL Studio, load plugins, or render audio are not exposed, regardless of what the model is prompted with.

To report a vulnerability, open a private security advisory on this repository (Security tab, "Report a vulnerability"). Please do not open a public issue for security problems.
