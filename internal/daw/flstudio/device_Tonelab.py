# name=Tonelab

# Tonelab's half inside FL Studio. FL's Python cannot open a socket or a
# file, so requests arrive as MIDI system exclusive on the "Tonelab" port
# and answers go back the same way. One JSON object per message, ASCII
# only, since sysex carries seven-bit bytes. Manufacturer byte 0x7D is the
# non-commercial id, so no real device claims it.

import json

import device
import channels
import general
import ui
import mixer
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
        return {"playing": bool(transport.isPlaying()), "position": float(transport.getSongPos())}
    if op == "play":
        transport.start()
        return {"ok": True}
    if op == "stop":
        transport.stop()
        return {"ok": True}
    track = int(request.get("track", -1))
    if track < 0 or track >= mixer.trackCount() - 1:
        return {"error": "no such track"}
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
