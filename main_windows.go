package main

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
)

const (
	configName = "f_trigger.json"
	logName    = "f_trigger.log"
	idlePoll   = 100 * time.Millisecond // while paused or game not focused
	uiPoll     = 50 * time.Millisecond  // mark-setting and check screens

	hkPause = 1
	hkMark  = 2
	hkSave  = 3
)

var (
	stdin             = bufio.NewReader(os.Stdin) // the only reader of stdin
	logFile io.Writer = io.Discard                // f_trigger.log once opened
	stop              = make(chan os.Signal, 1)   // Ctrl+C: leave the current screen
)

func main() {
	runtime.LockOSThread() // global hotkeys are bound to this OS thread
	defer func() {
		if r := recover(); r != nil {
			logf("CRASH: %v\n%s", r, debug.Stack())
			waitEnter()
			os.Exit(2)
		}
	}()
	if err := realMain(); err != nil {
		logf("ERROR: %v", err)
		waitEnter()
		os.Exit(1)
	}
}

func realMain() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	dir := filepath.Dir(exe)
	lf, err := os.OpenFile(filepath.Join(dir, logName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("opening log file: %w", err)
	}
	defer lf.Close()
	logFile = lf
	logf("--- started")

	if err := InitProcess(); err != nil {
		return err
	}
	cfgPath := filepath.Join(dir, configName)
	if _, err := EnsureConfigFile(cfgPath); err != nil {
		return fmt.Errorf("creating %s: %w", cfgPath, err)
	}
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)

	for {
		fmt.Println()
		fmt.Println("=== F Trigger ===")
		fmt.Println("  1) Set marks  - pick the spots on the button to watch")
		fmt.Println("  2) Check      - live view of what each mark sees")
		fmt.Println("  3) Run        - watch the marks and press F on green")
		fmt.Println("  4) Quit")
		fmt.Print("Choose 1-4, then Enter: ")
		line, err := stdin.ReadString('\n')
		if err != nil {
			return fmt.Errorf("could not read the menu choice from the console: %w", err)
		}
		drainStop()
		switch strings.TrimSpace(line) {
		case "1":
			err = setMarks(cfgPath)
		case "2":
			err = withConfig(cfgPath, check)
		case "3":
			err = withConfig(cfgPath, run)
		case "4", "q", "Q":
			logf("--- quit")
			return nil
		default:
			fmt.Println("Type 1, 2, 3 or 4.")
			continue
		}
		if err != nil {
			logf("ERROR: %v", err) // show it and go back to the menu
		}
	}
}

func withConfig(path string, mode func(Config) error) error {
	cfg, err := LoadConfig(path)
	if err != nil {
		return fmt.Errorf("%w\n\nNo usable marks yet: choose 1) Set marks first", err)
	}
	return mode(cfg)
}

func drainStop() {
	for {
		select {
		case <-stop:
		default:
			return
		}
	}
}

func stopped() bool {
	select {
	case <-stop:
		return true
	default:
		return false
	}
}

// colourAt reads one pixel through the same capture path Run uses.
func colourAt(p Point) (RGB, error) {
	c, err := NewCapturer(Rect{Left: p.X, Top: p.Y, W: 1, H: 1})
	if err != nil {
		return RGB{}, err
	}
	defer c.Close()
	px, err := c.Grab()
	if err != nil {
		return RGB{}, err
	}
	return RGB{R: px[2], G: px[1], B: px[0]}, nil
}

func tag(c RGB, cls Classifier) string {
	switch {
	case Matches(c, cls.Green, cls.Tolerance):
		return "GREEN"
	case Matches(c, cls.Red, cls.Tolerance):
		return "RED"
	}
	return "other"
}

func isOwnWindow(title string) bool {
	t := strings.ToLower(title)
	return title == "" || strings.Contains(t, "f trigger") || strings.Contains(t, "f_trigger")
}

func setMarks(cfgPath string) error {
	// Colours/tolerance for the live readout; fall back to defaults if marks are not set yet.
	cls := Classifier{Green: RGB{0x21, 0xC6, 0x38}, Red: RGB{0xEE, 0x29, 0x1E}, Tolerance: 30}
	if cfg, err := LoadConfig(cfgPath); err == nil {
		cls = cfg.Classifier
	}
	var hk HotkeySet
	defer hk.Close()
	if err := hk.Register(hkMark, vkF9, "F9"); err != nil {
		return err
	}
	if err := hk.Register(hkSave, vkF10, "F10"); err != nil {
		return err
	}

	fmt.Println()
	fmt.Println("SET MARKS")
	fmt.Println("  1. Click into the game so it is the focused window, with the button on screen.")
	fmt.Println("  2. Hover over a solid part of the button (not the icon or text) and press F9.")
	fmt.Println("     Add 2-3 marks spread out: left end, centre just above the text, right end.")
	fmt.Println("  3. Press F10 to save. Ctrl+C here cancels without saving.")
	fmt.Println()

	var marks []Point
	title := ""
	var fg ForegroundWatcher
	for !stopped() {
		for _, id := range hk.Poll() {
			switch id {
			case hkMark:
				p, err := CursorPos()
				if err != nil {
					return err
				}
				c, err := colourAt(p)
				if err != nil {
					return err
				}
				win := fg.Title()
				switch {
				case isOwnWindow(win):
					status("Mark ignored: click into the game first so it is the focused window.")
				case title != "" && win != title:
					status(fmt.Sprintf("Mark ignored: focused window is %q, earlier marks were in %q.", win, title))
				case len(marks) == 16:
					status("Maximum 16 marks. Press F10 to save.")
				default:
					title = win
					marks = append(marks, p)
					status(fmt.Sprintf("Mark %d at (%d, %d)  colour %s [%s]  window %q", len(marks), p.X, p.Y, c, tag(c, cls), win))
				}
			case hkSave:
				if len(marks) == 0 {
					status("No marks yet: hover over the button in the game and press F9.")
					continue
				}
				if err := SaveMarks(cfgPath, title, marks); err != nil {
					return err
				}
				status(fmt.Sprintf("Saved %d mark(s) for window %q.", len(marks), title))
				return nil
			}
		}
		p, err := CursorPos()
		if err != nil {
			return err
		}
		c, err := colourAt(p)
		if err != nil {
			return err
		}
		fmt.Printf("\rCursor (%5d, %5d)  colour %s [%-5s]  marks: %d   ", p.X, p.Y, c, tag(c, cls), len(marks))
		time.Sleep(uiPoll)
	}
	status("Cancelled; nothing saved.")
	return nil
}

func check(cfg Config) error {
	rect := CaptureRect(cfg.Points, cfg.SampleBox)
	capt, err := NewCapturer(rect)
	if err != nil {
		return err
	}
	defer capt.Close()
	samples := make([]RGB, len(cfg.Points))
	var fg ForegroundWatcher
	fmt.Println()
	fmt.Println("CHECK: switch the button between green and red; every mark should follow. Ctrl+C to go back.")
	for !stopped() {
		px, err := capt.Grab()
		if err != nil {
			return err
		}
		SamplePoints(px, rect, cfg.Points, cfg.SampleBox, samples)
		var b strings.Builder
		for i, s := range samples {
			fmt.Fprintf(&b, "%d:%s ", i+1, tag(s, cfg.Classifier))
		}
		fmt.Printf("\r%s=> %-5s  game focused: %-5v   ", b.String(), cfg.Classifier.Classify(samples), fg.Contains(cfg.GameWindowTitle))
		time.Sleep(uiPoll)
	}
	fmt.Println()
	return nil
}

func run(cfg Config) error {
	rect := CaptureRect(cfg.Points, cfg.SampleBox)
	capt, err := NewCapturer(rect)
	if err != nil {
		return err
	}
	defer capt.Close()
	var hk HotkeySet
	defer hk.Close()
	if err := hk.Register(hkPause, vkF8, "F8"); err != nil {
		return err
	}

	samples := make([]RGB, len(cfg.Points))
	pr := NewPresser(cfg.PressHold, cfg.RetryAfter)
	// F must never be left held down, whatever way this function exits.
	defer func() {
		if pr.Release() {
			if err := SendF(true); err != nil {
				logf("ERROR releasing F: %v", err)
			}
		}
	}()
	var fg ForegroundWatcher
	paused, focused, active := false, false, false
	presses := 0

	fmt.Println()
	logf("RUNNING with %d mark(s). Only acts while %q is focused.", len(cfg.Points), cfg.GameWindowTitle)
	logf("On green: press F once (held %v). Presses again only if still green after %v.", cfg.PressHold, cfg.RetryAfter)
	logf("F8 = pause/resume. Ctrl+C = back to menu. You can minimise this window.")
	for !stopped() {
		if len(hk.Poll())%2 == 1 {
			paused = !paused
			Beep()
			logf("%s", map[bool]string{true: "PAUSED", false: "RESUMED"}[paused])
		}
		if f := fg.Contains(cfg.GameWindowTitle); f != focused {
			focused = f
			logf("game %s", map[bool]string{true: "focused - watching", false: "not focused - idle"}[focused])
		}
		if paused || !focused {
			if pr.Release() {
				if err := SendF(true); err != nil {
					return err
				}
			}
			active = false
			time.Sleep(idlePoll)
			continue
		}

		px, err := capt.Grab()
		if err != nil {
			return err
		}
		SamplePoints(px, rect, cfg.Points, cfg.SampleBox, samples)
		state := cfg.Classifier.Classify(samples)

		switch pr.Step(state, time.Now()) {
		case KeyDown:
			if err := SendF(false); err != nil {
				return err
			}
			presses++
			active = true
			if presses == 1 {
				logf("green -> pressed F")
			} else {
				logf("still green after %v -> pressed F again (#%d)", cfg.RetryAfter, presses)
			}
		case KeyUp:
			if err := SendF(true); err != nil {
				return err
			}
		}
		if active && state == StateRed {
			active = false
			logf("red -> done (%d press(es))", presses)
			presses = 0
		}
		time.Sleep(cfg.Poll)
	}
	logf("Stopped.")
	return nil
}

// status prints an event line over the live \r readout and records it in the log file.
func status(msg string) {
	fmt.Printf("\r%-100s\n", msg)
	fmt.Fprintf(logFile, "%s  %s\n", time.Now().Format("15:04:05"), msg)
}

func logf(format string, a ...any) {
	line := fmt.Sprintf("%s  %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, a...))
	fmt.Print(line)
	fmt.Fprint(logFile, line)
}

// waitEnter keeps the window open so a fatal message can be read, even if console input is broken.
func waitEnter() {
	fmt.Print("Press Enter to close.")
	if _, err := stdin.ReadString('\n'); err != nil {
		time.Sleep(60 * time.Second)
	}
}
