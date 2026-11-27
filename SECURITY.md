# Security

API keys for the model endpoint and the optional web search provider live in the macOS Keychain, or come from `TONELAB_API_KEY` and `TONELAB_SEARCH_API_KEY` in the environment. The settings file at `~/Library/Application Support/tonelab/config.json` holds no keys. Keys never reach the desktop window, the logs or trace spans, and the MCP server does not read them.

The agent reaches FL Studio only through the commands that `internal/daw/flstudio/device_Tonelab.py` answers, over the local `Tonelab` CoreMIDI port. The script answers mixer, plugin, channel rack, pattern, playlist, marker, transport and window commands, and any other request gets an error. Names that come from the project reach the model quoted and stripped of control characters.

To report a vulnerability, open a private security advisory on this repository (Security tab, "Report a vulnerability"). Please do not open a public issue for security problems.
