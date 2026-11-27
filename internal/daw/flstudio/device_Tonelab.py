# name=Tonelab

# Tonelab's half inside FL Studio. FL's Python cannot open a socket or a
# file, so requests arrive as MIDI system exclusive on the "Tonelab" port
# and answers go back the same way. One JSON object per message, ASCII
# only, since sysex carries seven-bit bytes. Manufacturer byte 0x7D is the
# non-commercial id, so no real device claims it.

import json

import arrangement
import channels
import device
import general
import midi
import ui
import mixer
import patterns
import playlist
import plugins
import transport

TAG = bytes([0xF0, 0x7D])
END = bytes([0xF7])

# Mix properties by the names Tonelab uses. Panning is FL's -1..1 here; the
# other side folds it to 0..1.
GET = {
    "volume": mixer.getTrackVolume,
    "pan": mixer.getTrackPan,
    "mute": mixer.isTrackMuted,
    "solo": mixer.isTrackSolo,
}
SET = {
    "volume": mixer.setTrackVolume,
    "pan": mixer.setTrackPan,
    "mute": lambda t, v: mixer.muteTrack(t, int(bool(v))),
    "solo": lambda t, v: mixer.soloTrack(t, int(bool(v))),
}

MAX_SLOTS = 10

CHANNEL_TYPES = {
    0: "sampler",
    1: "hybrid",
    2: "generator",
    3: "layer",
    4: "audio_clip",
    5: "auto_clip",
}


def search_normalized(set_value, read_units, want):
    # FL setters take 0..1 while its getters report dB or Hz on curves the
    # stubs do not document; bisect on FL's own reading (monotonic).
    lo, hi = 0.0, 1.0
    for _ in range(30):
        mid = (lo + hi) / 2
        set_value(mid)
        if float(read_units()) < want:
            lo = mid
        else:
            hi = mid
    set_value(hi)


def current_tempo_bpm():
    # FL 2026 returns tempo in thousandths of a BPM even with asInt=False,
    # despite the stubs documenting a plain float.
    t = float(mixer.getCurrentTempo(False))
    return t / 1000.0 if t > 1000 else t


def channel_snapshot(ch):
    ctype = int(channels.getChannelType(ch))
    return {
        "n": ch + 1,
        "name": channels.getChannelName(ch),
        "type": ctype,
        "type_name": CHANNEL_TYPES.get(ctype, "unknown"),
        "target_track": int(channels.getTargetFxTrack(ch)),
        "color": int(channels.getChannelColor(ch)) & 0xFFFFFF,
        "volume": float(channels.getChannelVolume(ch)),
        "volume_db": float(channels.getChannelVolume(ch, True)),
        "pan": float(channels.getChannelPan(ch)),
        "pitch": float(channels.getChannelPitch(ch, 0)),
        "pitch_cents": int(channels.getChannelPitch(ch, 1)),
        "muted": bool(channels.isChannelMuted(ch)),
        "soloed": bool(channels.isChannelSolo(ch)),
        "selected": bool(channels.isChannelSelected(ch)),
    }


def _set_channel_field(ch, param, request):
    val = request.get("value")
    if param == "name":
        channels.setChannelName(ch, str(val))
    elif param == "color":
        channels.setChannelColor(ch, int(val) & 0xFFFFFF)
    elif param == "target_track":
        target = int(val)
        if target < 0 or target >= mixer.trackCount() - 1:
            return {"error": "no such track"}
        channels.setTargetFxTrack(ch, target)
    elif param == "volume":
        channels.setChannelVolume(ch, float(val))
    elif param == "volume_db":
        # Channel faders use a different curve from mixer faders, so search
        # FL's own dB reading instead of converting with the mixer formula.
        search_normalized(lambda v: channels.setChannelVolume(ch, v),
                          lambda: channels.getChannelVolume(ch, True), float(val))
    elif param == "pan":
        channels.setChannelPan(ch, float(val))
    elif param == "pitch":
        mode = int(request.get("mode", 0))
        if mode not in (0, 1):
            return {"error": "unsupported pitch mode"}
        channels.setChannelPitch(ch, float(val), mode)
    elif param == "mute":
        channels.muteChannel(ch, 1 if bool(val) else 0)
    elif param == "solo":
        channels.soloChannel(ch, 1 if bool(val) else 0)
    elif param == "selected":
        if request.get("exclusive"):
            channels.selectOneChannel(ch)
        else:
            channels.selectChannel(ch, 1 if bool(val) else 0)
    else:
        return {"error": "no such channel parameter"}
    return {"ok": True}


def handle_channel(op, request):
    count = channels.channelCount()
    if op == "chlist":
        return {"channels": [channel_snapshot(i) for i in range(count)]}
    ch = int(request.get("channel", -1))
    if ch < 0 or ch >= count:
        return {"error": "no such channel"}
    if op == "chget":
        return channel_snapshot(ch)
    if op == "chset":
        return _set_channel_field(ch, request.get("param"), request)
    if op == "chstepsget":
        pat = int(request.get("pattern", 0))
        active = patterns.patternNumber()
        if pat > 0 and pat != active:
            return {"error": "switch to pattern %d first to read its steps" % pat}
        steps_n = max(1, min(64, int(request.get("steps", 16))))
        return {"channel": ch + 1, "pattern": active, "steps": [{"step": i + 1, "on": bool(channels.getGridBit(ch, i))} for i in range(steps_n)]}
    if op == "chstepsset":
        pat = int(request.get("pattern", 0))
        if pat > 0:
            if pat > patterns.patternCount():
                return {"error": "no such pattern"}
            if pat != patterns.patternNumber():
                patterns.jumpToPattern(pat)
        for item in request.get("steps", []):
            pos = int(item["step"]) - 1
            if pos < 0:
                return {"error": "step must be >= 1"}
            channels.setGridBit(ch, pos, bool(item["on"]))
        return {"ok": True}
    if op == "chquantize":
        channels.quickQuantize(ch, 1 if request.get("start_only", True) else 0)
        return {"ok": True}
    if op == "cheditor":
        vis = request.get("visible", None)
        channels.showEditor(ch, -1 if vis is None else (1 if bool(vis) else 0))
        return {"ok": True}
    return {"error": "unknown channel op %r" % op}


def pattern_snapshot(idx):
    return {
        "n": idx,
        "name": patterns.getPatternName(idx),
        "active": patterns.patternNumber() == idx,
        "length": int(patterns.getPatternLength(idx)),
        "color": int(patterns.getPatternColor(idx)) & 0xFFFFFF,
        "selected": bool(patterns.isPatternSelected(idx)),
    }


def handle_pattern(op, request):
    count = max(patterns.patternCount(), patterns.patternNumber())
    if op == "patlist":
        return {"patterns": [pattern_snapshot(i) for i in range(1, count + 1)]}
    if op == "patcreate":
        patterns.findFirstNextEmptyPat(midi.FFNEP_FindFirst | midi.FFNEP_DontPromptName)
        new_idx = patterns.patternNumber()
        if request.get("name"):
            patterns.setPatternName(new_idx, str(request["name"]))
        return pattern_snapshot(new_idx)
    if op == "patclone":
        pat = int(request.get("pattern", patterns.patternNumber()))
        if pat < 1 or pat > count:
            return {"error": "no such pattern"}
        patterns.clonePattern(pat)
        return pattern_snapshot(patterns.patternNumber())
    pat = int(request.get("pattern", 0))
    if pat < 1 or pat > count:
        return {"error": "no such pattern"}
    if op == "patget":
        return pattern_snapshot(pat)
    if op == "patselect":
        patterns.selectPattern(pat, 1 if bool(request.get("selected", True)) else 0)
    elif op == "patjump":
        patterns.jumpToPattern(pat)
    elif op == "patname":
        patterns.setPatternName(pat, str(request.get("name", "")))
    elif op == "patcolor":
        patterns.setPatternColor(pat, int(request.get("color", 0)) & 0xFFFFFF)
    else:
        return {"error": "unknown pattern op %r" % op}
    return {"ok": True}


def playlist_snapshot(idx):
    return {
        "n": idx,
        "name": playlist.getTrackName(idx),
        "color": int(playlist.getTrackColor(idx)) & 0xFFFFFF,
        "muted": bool(playlist.isTrackMuted(idx)),
        "soloed": bool(playlist.isTrackSolo(idx)),
        "selected": bool(playlist.isTrackSelected(idx)),
    }


def handle_playlist(op, request):
    total = playlist.trackCount()
    if op == "pllist":
        offset = max(0, int(request.get("offset", 0)))
        limit = max(1, min(100, int(request.get("limit", 50))))
        end = min(total, offset + limit)
        return {"total": total, "tracks": [playlist_snapshot(i) for i in range(offset + 1, end + 1)]}
    idx = int(request.get("track", 0))
    if idx < 1 or idx > total:
        return {"error": "no such playlist track"}
    if op == "plget":
        return playlist_snapshot(idx)
    if op == "plset":
        param = request.get("param")
        val = request.get("value")
        if param == "name":
            playlist.setTrackName(idx, str(val))
        elif param == "color":
            playlist.setTrackColor(idx, int(val) & 0xFFFFFF)
        elif param == "mute":
            playlist.muteTrack(idx, 1 if bool(val) else 0)
        elif param == "solo":
            playlist.soloTrack(idx, 1 if bool(val) else 0)
        elif param == "selected":
            want = bool(val)
            if bool(playlist.isTrackSelected(idx)) != want:
                playlist.selectTrack(idx)
        else:
            return {"error": "no such playlist parameter"}
        return {"ok": True}
    return {"error": "unknown playlist op %r" % op}


def marker_names():
    out = []
    for i in range(128):
        name = arrangement.getMarkerName(i)
        if not name:
            break
        out.append(name)
    return out


def handle_markers(op, request):
    if op == "markers":
        out = []
        for i in range(128):
            name = arrangement.getMarkerName(i)
            if not name:
                break
            out.append({"index": i, "name": name})
        return {"markers": out}
    # addAutoTimeMarker toggles: on a tick that already has a marker it
    # deletes that marker instead of adding one, and FL exposes no marker
    # times, so compare names before and after to tell what happened.
    if op == "marker_add":
        name = str(request.get("name", ""))
        ticks = request.get("ticks", None)
        t = int(ticks) if ticks is not None else int(arrangement.currentTime(0))
        before = marker_names()
        arrangement.addAutoTimeMarker(t, name)
        after = marker_names()
        if len(after) < len(before):
            removed = [n for n in before if n not in after or before.count(n) > after.count(n)]
            old = removed[0] if removed else ""
            arrangement.addAutoTimeMarker(t, old)
            return {"error": "marker exists at that position: %r" % old}
        return {"ok": True, "ticks": t}
    if op == "marker_remove":
        t = int(request.get("ticks", -1))
        probe = "tonelab-remove-probe"
        arrangement.addAutoTimeMarker(t, probe)
        if probe in marker_names():
            arrangement.addAutoTimeMarker(t, probe)
            return {"error": "no marker at that position"}
        return {"ok": True}
    if op == "marker_jump":
        delta = int(request.get("delta", 0))
        if delta == 0:
            return {"error": "delta must be non-zero"}
        arrangement.jumpToMarker(delta, bool(request.get("select", False)))
        return {"ok": True}
    return {"error": "unknown marker op %r" % op}


def handle_transport_set(op, request):
    if op == "trset_pos":
        if "ticks" in request:
            # Absolute ticks (mode 2) work even when the song is empty, where
            # fractional positions always collapse to 0.
            transport.setSongPos(int(request["ticks"]), 2)
        else:
            transport.setSongPos(float(request.get("position", 0.0)))
        return {"ok": True}
    if op == "trset_loop":
        want = 1 if request.get("mode") == "song" else 0
        if transport.getLoopMode() != want:
            transport.setLoopMode()
        return {"ok": True}
    if op == "trset_speed":
        transport.setPlaybackSpeed(float(request.get("speed", 1.0)))
        return {"ok": True}
    if op == "trset_rec":
        want = bool(request.get("enabled", False))
        if bool(transport.isRecording()) != want:
            transport.record()
        return {"ok": True}
    if op == "trset_tempo":
        bpm = float(request.get("bpm", 120.0))
        general.processRECEvent(midi.REC_Tempo, int(round(bpm * 1000)), midi.REC_Control | midi.REC_UpdateControl)
        return {"ok": True}
    if op == "trset_metro":
        want = bool(request.get("enabled", False))
        if bool(ui.isMetronomeEnabled()) != want:
            transport.globalTransport(midi.FPT_Metronome, 1)
        return {"ok": True}
    if op == "trset_precount":
        want = bool(request.get("enabled", False))
        if bool(ui.isPrecountEnabled()) != want:
            transport.globalTransport(midi.FPT_CountDown, 1)
        return {"ok": True}
    return {"error": "unknown transport op %r" % op}


def handle_mixer_extra(op, track, request):
    if op == "mixinfo":
        return {
            "n": track,
            "name": "Master" if track == 0 else mixer.getTrackName(track),
            "color": int(mixer.getTrackColor(track)) & 0xFFFFFF,
            "armed": bool(mixer.isTrackArmed(track)),
            "stereo_sep": float(mixer.getTrackStereoSep(track)),
            "polarity_reversed": bool(mixer.isTrackRevPolarity(track)),
            "swap_channels": bool(mixer.isTrackSwapChannels(track)),
            "slots_enabled": bool(mixer.isTrackSlotsEnabled(track)),
        }
    if op == "mixset_extra":
        param = request.get("param")
        val = request.get("value")
        if param == "name":
            mixer.setTrackName(track, str(val))
        elif param == "color":
            mixer.setTrackColor(track, int(val) & 0xFFFFFF)
        elif param == "armed":
            if bool(mixer.isTrackArmed(track)) != bool(val):
                mixer.armTrack(track)
        elif param == "stereo_sep":
            mixer.setTrackStereoSep(track, float(val))
        elif param == "polarity":
            mixer.revTrackPolarity(track, bool(val))
        elif param == "swap_channels":
            mixer.swapTrackChannels(track, bool(val))
        elif param == "slots_enabled":
            mixer.enableTrackSlots(track, bool(val))
        else:
            return {"error": "no such mixer extra parameter"}
        return {"ok": True}
    if op == "mixeq_get":
        count = max(1, int(mixer.getEqBandCount()))
        bands = []
        for b in range(count):
            bands.append({
                "band": b + 1,
                "gain": float(mixer.getEqGain(track, b, 0)),
                "gain_db": float(mixer.getEqGain(track, b, 1)),
                "frequency": float(mixer.getEqFrequency(track, b, 0)),
                "frequency_hz": float(mixer.getEqFrequency(track, b, 1)),
                "bandwidth": float(mixer.getEqBandwidth(track, b)),
            })
        return {"bands": bands}
    if op == "mixeq_set":
        b = int(request.get("band", -1))
        if b < 0 or b >= mixer.getEqBandCount():
            return {"error": "invalid EQ band"}
        if "gain" in request:
            mixer.setEqGain(track, b, float(request["gain"]))
        if "frequency" in request:
            mixer.setEqFrequency(track, b, float(request["frequency"]))
        if "bandwidth" in request:
            mixer.setEqBandwidth(track, b, float(request["bandwidth"]))
        if "gain_db" in request:
            search_normalized(lambda v: mixer.setEqGain(track, b, v),
                              lambda: mixer.getEqGain(track, b, 1), float(request["gain_db"]))
        if "frequency_hz" in request:
            search_normalized(lambda v: mixer.setEqFrequency(track, b, v),
                              lambda: mixer.getEqFrequency(track, b, 1), float(request["frequency_hz"]))
        return {"ok": True}
    if op == "mixlink":
        ch = int(request.get("channel", -1))
        if ch < 0 or ch >= channels.channelCount():
            return {"error": "no such channel"}
        mixer.setTrackNumber(track)
        channels.selectOneChannel(ch)
        mixer.linkTrackToChannel(midi.ROUTE_ToThis)
        return {"ok": True}
    return {"error": "unknown mixer op %r" % op}


def handle_plugin_control(op, request):
    index = int(request.get("index", -1))
    slot = int(request.get("slot", -1))
    if op == "plugwindow" and slot < 0:
        # Any channel has an editor window, including FL's built-in Sampler,
        # which plugins.isValid does not count as a plugin.
        if index < 0 or index >= channels.channelCount():
            return {"error": "no such channel"}
        channels.showEditor(index, 1 if bool(request.get("visible", True)) else 0)
        return {"ok": True}
    if not plugins.isValid(index, slot):
        return {"error": "no plugin with presets at that channel or slot"}
    if op == "plugpresets":
        return {"count": int(plugins.getPresetCount(index, slot))}
    if op == "plugpreset_step":
        delta = int(request.get("delta", 1))
        if delta >= 0:
            plugins.nextPreset(index, slot)
        else:
            plugins.prevPreset(index, slot)
        return {"ok": True}
    if op == "plugwindow":
        vis = bool(request.get("visible", True))
        if not vis:
            return {"error": "FL Studio cannot hide mixer FX plugin windows via scripting"}
        mixer.focusEditor(index, slot)
        return {"ok": True}
    return {"error": "unknown plugin op %r" % op}


WINDOWS = {
    "mixer": midi.widMixer,
    "channel_rack": midi.widChannelRack,
    "playlist": midi.widPlaylist,
    "piano_roll": midi.widPianoRoll,
    "browser": midi.widBrowser,
}


def handle_ui(op, request):
    if op == "uistate":
        return {"windows": [{"name": k, "visible": bool(ui.getVisible(w)), "focused": bool(ui.getFocused(w))} for k, w in WINDOWS.items()]}
    if op == "uihint":
        ui.setHintMsg(str(request.get("message", "")))
        return {"ok": True}
    if op == "uiwin":
        win = request.get("window", "")
        wid = WINDOWS.get(win)
        if wid is None:
            return {"error": "unknown window %r" % win}
        action = request.get("action")
        if action == "show":
            ui.showWindow(wid)
        elif action == "hide":
            ui.hideWindow(wid)
        elif action == "focus":
            ui.setFocused(wid)
        else:
            return {"error": "unknown window action %r" % action}
        return {"ok": True}
    return {"error": "unknown ui op %r" % op}


def reply(request, body):
    body["id"] = request.get("id")
    device.midiOutSysex(TAG + json.dumps(body, ensure_ascii=True).encode("ascii") + END)


def handle(request):
    op = request.get("op")
    if op == "ping":
        return {"ok": True, "fl_version": ui.getVersion(5), "scripting_api": general.getVersion()}
    if op == "tracks":
        return {"tracks": [{"n": t, "name": "Master" if t == 0 else mixer.getTrackName(t)} for t in range(mixer.trackCount() - 1)]}
    if op == "undo":
        # undo() toggles the last step (a second call redoes it); undoUp() walks back through history.
        general.undoUp()
        return {"ok": True}
    if op == "transport_state":
        return {
            "playing": bool(transport.isPlaying()),
            "position": float(transport.getSongPos()),
            "position_ticks": int(transport.getSongPos(2)),
            "ppq": int(general.getRecPPQ()),
            "loop_mode": "song" if transport.getLoopMode() == 1 else "pattern",
            "recording": bool(transport.isRecording()),
            "tempo_bpm": current_tempo_bpm(),
            "metronome": bool(ui.isMetronomeEnabled()),
            "precount": bool(ui.isPrecountEnabled()),
        }
    if op == "play":
        transport.start()
        return {"ok": True}
    if op == "stop":
        transport.stop()
        return {"ok": True}
    if op.startswith("marker"):
        return handle_markers(op, request)
    if op.startswith("trset_"):
        return handle_transport_set(op, request)
    if op.startswith("ch"):
        return handle_channel(op, request)
    if op.startswith("pat"):
        return handle_pattern(op, request)
    # "plug" must come before "pl": the playlist prefix would swallow it.
    if op.startswith("plug"):
        return handle_plugin_control(op, request)
    if op.startswith("pl"):
        return handle_playlist(op, request)
    if op.startswith("ui"):
        return handle_ui(op, request)
    track = int(request.get("track", -1))
    if track < 0 or track >= mixer.trackCount() - 1:
        return {"error": "no such track"}
    if op.startswith("mix"):
        return handle_mixer_extra(op, track, request)
    if op == "get":
        if request.get("name") == "volume_db":
            return {"value": float(mixer.getTrackVolume(track, 1))}
        getter = GET.get(request.get("name"))
        if getter is None:
            return {"error": "no such parameter"}
        return {"value": getter(track)}
    if op == "set":
        setter = SET.get(request.get("name"))
        if setter is None:
            return {"error": "no such parameter"}
        setter(track, request.get("value"))
        return {"ok": True}
    if op == "routeget":
        getter = getattr(mixer, "getRouteToLevel", None)
        if getter is None:
            return {"error": "send read-back requires scripting API v36"}
        destination = int(request["to"])
        routed = bool(mixer.getRouteSendActive(track, destination))
        return {"routed": routed, "value": getter(track, destination) if routed else 0.0}
    if op == "route":
        destination = int(request["to"])
        if not mixer.getRouteSendActive(track, destination):
            mixer.setRouteTo(track, destination, True)
            mixer.afterRoutingChanged()
        mixer.setRouteToLevel(track, destination, float(request["value"]))
        return {"ok": True}
    if op == "routeremove":
        mixer.setRouteTo(track, int(request["to"]), False)
        mixer.afterRoutingChanged()
        return {"ok": True}
    if op == "fx":
        # Names and counts only. A wrapped third-party plugin reports
        # thousands of parameters (measured: 4240 for an Audio Unit
        # reverb), and one sysex tops out between 64 and 128 KB, so the
        # names come by page. Instruments live in the channel rack rather
        # than in a mixer slot; the ones routed to this track are listed
        # first, as an instrument sits first in a chain elsewhere. A
        # channel is addressed as (channel, -1) in FL's API, which is what
        # "slot" -1 means from here on.
        chain = []
        for c in range(channels.channelCount()):
            if channels.getTargetFxTrack(c) == track and plugins.isValid(c, -1):
                chain.append({"channel": c, "slot": -1, "name": plugins.getPluginName(c, -1), "count": plugins.getParamCount(c, -1)})
        for slot in range(MAX_SLOTS):
            if plugins.isValid(track, slot):
                chain.append({"channel": track, "slot": slot, "name": plugins.getPluginName(track, slot), "count": plugins.getParamCount(track, slot)})
        return {"fx": chain}
    slot = int(request.get("slot", -1))
    index = int(request.get("channel", track))
    if op == "params":
        if not plugins.isValid(index, slot):
            return {"error": "no such effect"}
        start = int(request.get("from", 0))
        stop = min(start + int(request.get("n", 256)), plugins.getParamCount(index, slot))
        return {"params": [[p, plugins.getParamName(p, index, slot), plugins.getParamValueString(p, index, slot)] for p in range(start, stop)]}
    param = int(request.get("param", -1))
    if not plugins.isValid(index, slot) or param < 0 or param >= plugins.getParamCount(index, slot):
        return {"error": "no such effect parameter"}
    if op == "fxget":
        return {"value": plugins.getParamValue(param, index, slot), "str": plugins.getParamValueString(param, index, slot)}
    if op == "fxset":
        plugins.setParamValue(float(request.get("value")), param, index, slot)
        return {"ok": True}
    return {"error": "unknown op %r" % op}


def OnInit():
    print("Tonelab bridge ready")


def OnSysEx(event):
    raw = bytes(event.sysex)
    if not raw.startswith(TAG):
        return
    try:
        request = json.loads(raw[len(TAG):-1].decode("ascii"))
    except Exception as e:
        print("Tonelab: unreadable request: %s" % e)
        return
    event.handled = True
    try:
        reply(request, handle(request))
    except Exception as e:
        reply(request, {"error": str(e)})
