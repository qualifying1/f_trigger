#Requires AutoHotkey v2.0
#SingleInstance Force

; ============================================================
;  Keyboard + mouse recorder / looping playback
;    F9  = start / stop recording
;    F10 = start / stop looped playback
;    F12 = quit the script
;  Records: keys, mouse movement, mouse buttons, scroll wheel.
; ============================================================

; Many games ignore the default SendInput mode; Event mode is more reliable.
; If input doesn't register in your game, try changing this to "Input".
SendMode "Event"
SetKeyDelay -1, -1        ; timing comes from the recording, not from AHK
SetMouseDelay -1
SetDefaultMouseSpeed 0
CoordMode "Mouse", "Screen"   ; positions are recorded as screen coordinates
CoordMode "ToolTip", "Screen" ; status messages sit in the top-left corner,
                              ; away from the cursor so they never block clicks

MOUSE_POLL_MS := 10       ; how often mouse position is sampled while recording

events    := []
recording := false
playing   := false
lastTick  := 0
lastX     := 0
lastY     := 0

Status("Macro script running. F9 = record, F10 = play, F12 = quit", 4000)

; ---------------- keyboard capture ----------------
; "V" = keys still reach the game while recording
ih := InputHook("V")
ih.KeyOpt("{All}", "N")              ; notify on every key down/up
ih.KeyOpt("{F9}{F10}{F12}", "-N")    ; but don't record the control keys
ih.OnKeyDown := (hook, vk, sc) => AddEvent({type: "key", key: KeyName(vk, sc), dir: "down"})
ih.OnKeyUp   := (hook, vk, sc) => AddEvent({type: "key", key: KeyName(vk, sc), dir: "up"})

KeyName(vk, sc) => "vk" Format("{:02X}", vk) "sc" Format("{:03X}", sc)

; ---------------- mouse button / wheel capture ----------------
; "~" lets the click through to the game; "*" catches it with modifiers held.
#HotIf recording
~*LButton::      AddEvent({type: "key", key: "LButton", dir: "down"})
~*LButton Up::   AddEvent({type: "key", key: "LButton", dir: "up"})
~*RButton::      AddEvent({type: "key", key: "RButton", dir: "down"})
~*RButton Up::   AddEvent({type: "key", key: "RButton", dir: "up"})
~*MButton::      AddEvent({type: "key", key: "MButton", dir: "down"})
~*MButton Up::   AddEvent({type: "key", key: "MButton", dir: "up"})
~*WheelUp::      AddEvent({type: "wheel", key: "WheelUp"})
~*WheelDown::    AddEvent({type: "wheel", key: "WheelDown"})
#HotIf

; ---------------- mouse movement capture ----------------
PollMouse() {
    global lastX, lastY
    MouseGetPos &x, &y
    if (x != lastX || y != lastY) {
        lastX := x, lastY := y
        AddEvent({type: "move", x: x, y: y})
    }
}

AddEvent(e) {
    global events, lastTick
    now := A_TickCount
    e.delay := now - lastTick
    lastTick := now
    events.Push(e)
}

; ---------------- controls ----------------
F9:: {
    global recording, playing, events, lastTick, lastX, lastY
    if playing
        return
    if !recording {
        events := []
        lastTick := A_TickCount
        ; start every loop from the cursor position recording began at
        MouseGetPos &lastX, &lastY
        events.Push({type: "move", x: lastX, y: lastY, delay: 0})
        ih.Start()
        SetTimer PollMouse, MOUSE_POLL_MS
        recording := true
        Status("● Recording... press F9 to stop")
    } else {
        ih.Stop()
        SetTimer PollMouse, 0
        recording := false
        ; keep the pause at the end so each loop has the same rhythm
        AddEvent({type: "wait"})
        Status("Recorded " events.Length " events. F10 to play.", 2500)
    }
}

F10:: {
    global playing, recording, events
    if recording || events.Length = 0
        return
    playing := !playing
    if playing {
        Status("▶ Playing on loop... press F10 to stop")
        SetTimer PlayLoop, -1   ; run in its own thread so F10 can stop it
    } else {
        Status("")
    }
}

F12::ExitApp

; ---------------- playback ----------------
PlayLoop() {
    global playing, events
    held := Map()
    while playing {
        for e in events {
            if !InterruptibleSleep(e.delay)
                break
            switch e.type {
                case "move":
                    MouseMove e.x, e.y, 0
                case "wheel":
                    Send "{" e.key "}"
                case "key":
                    Send "{" e.key " " e.dir "}"
                    if e.dir = "down"
                        held[e.key] := true
                    else if held.Has(e.key)
                        held.Delete(e.key)
            }
        }
    }
    ; never leave a key or mouse button stuck down when stopping mid-loop
    for key in held
        Send "{" key " up}"
    Status("")
}

; Sleeps in small chunks so pressing F10 stops playback promptly.
; Returns false if playback was stopped.
InterruptibleSleep(ms) {
    global playing
    endTick := A_TickCount + ms
    while A_TickCount < endTick {
        if !playing
            return false
        Sleep Min(50, endTick - A_TickCount)
    }
    return playing
}

; Shows a status message in the top-left corner; clears it after ms if given.
Status(text, ms := 0) {
    if text = ""
        ToolTip()
    else
        ToolTip text, 10, 10
    if ms
        SetTimer () => ToolTip(), -ms
}
