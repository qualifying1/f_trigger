package main

import (
	"fmt"
	"image/png"
	"os"
	"strings"
	"testing"
	"time"
)

// loadBGRA decodes a screenshot into the same top-down BGRA layout the Windows capturer produces.
func loadBGRA(t *testing.T, path string) ([]byte, Rect) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	b := img.Bounds()
	buf := make([]byte, b.Dx()*b.Dy()*4)
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			r, g, bl, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			i := (y*b.Dx() + x) * 4
			buf[i], buf[i+1], buf[i+2], buf[i+3] = byte(bl>>8), byte(g>>8), byte(r>>8), 255
		}
	}
	return buf, Rect{0, 0, b.Dx(), b.Dy()}
}

// crop simulates the capturer: copy the CaptureRect region out of a full frame.
func crop(full []byte, fullW int, r Rect) []byte {
	out := make([]byte, r.W*r.H*4)
	for y := 0; y < r.H; y++ {
		copy(out[y*r.W*4:(y+1)*r.W*4], full[((r.Top+y)*fullW+r.Left)*4:((r.Top+y)*fullW+r.Left+r.W)*4])
	}
	return out
}

func classifyScreenshot(t *testing.T, path string, pts []Point) ButtonState {
	full, fr := loadBGRA(t, path)
	cls := Classifier{Green: RGB{0x21, 0xC6, 0x38}, Red: RGB{0xEE, 0x29, 0x1E}, Tolerance: 30}
	rect := CaptureRect(pts, 3)
	samples := make([]RGB, len(pts))
	SamplePoints(crop(full, fr.W, rect), rect, pts, 3, samples)
	return cls.Classify(samples)
}

// Points in screenshot coordinates: left end, centre above the text, right end.
var bodyPoints = []Point{{20, 38}, {184, 17}, {350, 38}}

func TestScreenshotsClassify(t *testing.T) {
	if got := classifyScreenshot(t, "testdata/green.png", bodyPoints); got != StateGreen {
		t.Fatalf("green screenshot: got %v", got)
	}
	if got := classifyScreenshot(t, "testdata/red.png", bodyPoints); got != StateRed {
		t.Fatalf("red screenshot: got %v", got)
	}
}

func TestPointOnTextOrIconNeverMatches(t *testing.T) {
	for _, pts := range [][]Point{
		{{20, 38}, {184, 38}}, // one point on the white text
		{{20, 38}, {84, 38}},  // one point on the dark icon outline
	} {
		for _, img := range []string{"testdata/green.png", "testdata/red.png"} {
			if got := classifyScreenshot(t, img, pts); got != StateNone {
				t.Fatalf("%s %v: got %v, want none", img, pts, got)
			}
		}
	}
}

// simulate drives a Presser at a 10 ms tick over a timeline of states (one state per tick).
func simulate(p *Presser, states []ButtonState) (downs, ups []int, downAt []bool) {
	t0 := time.Unix(1000, 0)
	for i, s := range states {
		switch p.Step(s, t0.Add(time.Duration(i)*10*time.Millisecond)) {
		case KeyDown:
			downs = append(downs, i)
		case KeyUp:
			ups = append(ups, i)
		}
		downAt = append(downAt, p.IsDown())
	}
	return
}

func repeat(s ButtonState, n int) []ButtonState {
	out := make([]ButtonState, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func newTestPresser() *Presser { return NewPresser(50*time.Millisecond, 1000*time.Millisecond) }

func TestPresserPressesOnceDespiteLaggingGreen(t *testing.T) {
	// Game accepted the press, but the screen stays green for 300 ms before turning red.
	states := append(repeat(StateGreen, 30), repeat(StateRed, 20)...)
	downs, ups, downAt := simulate(newTestPresser(), states)
	if fmt.Sprint(downs) != "[0]" || fmt.Sprint(ups) != "[5]" {
		t.Fatalf("downs %v ups %v; want exactly one press at 0 released after 50 ms", downs, ups)
	}
	for i := 30; i < len(states); i++ {
		if downAt[i] {
			t.Fatalf("F held at tick %d while red", i)
		}
	}
}

func TestPresserRetriesOnlyWhenPressWasMissed(t *testing.T) {
	// Still green 1 s after the press: press again at 1000 ms and 2000 ms.
	downs, _, _ := simulate(newTestPresser(), repeat(StateGreen, 250))
	if fmt.Sprint(downs) != "[0 100 200]" {
		t.Fatalf("downs %v; want [0 100 200]", downs)
	}
}

func TestPresserOncePerGreenPhaseAcrossCycles(t *testing.T) {
	// enter (green->red), exit manually (red->green), enter again.
	states := append(append(append(repeat(StateGreen, 20), repeat(StateNone, 3)...), repeat(StateRed, 30)...), repeat(StateGreen, 20)...)
	downs, _, _ := simulate(newTestPresser(), states)
	if fmt.Sprint(downs) != "[0 53]" {
		t.Fatalf("downs %v; want one press per green phase [0 53]", downs)
	}
}

func TestPresserReleasesImmediatelyMidPress(t *testing.T) {
	p := NewPresser(500*time.Millisecond, 1000*time.Millisecond)
	downs, ups, _ := simulate(p, append(repeat(StateGreen, 3), StateRed))
	if fmt.Sprint(downs) != "[0]" || fmt.Sprint(ups) != "[3]" {
		t.Fatalf("downs %v ups %v; want press at 0 and release on the red tick 3", downs, ups)
	}
}

func TestPresserNeverPressesOnRedOrOther(t *testing.T) {
	downs, _, _ := simulate(newTestPresser(), append(repeat(StateRed, 30), repeat(StateNone, 30)...))
	if len(downs) != 0 {
		t.Fatalf("pressed at %v without green", downs)
	}
}

func TestPresserReleaseForcesKeyUp(t *testing.T) {
	p := NewPresser(time.Second, 2*time.Second)
	p.Step(StateGreen, time.Unix(1000, 0))
	if !p.Release() || p.IsDown() {
		t.Fatal("Release must report a needed key-up and clear the held state")
	}
	if p.Release() {
		t.Fatal("second Release must be a no-op")
	}
}

func TestCaptureRect(t *testing.T) {
	got := CaptureRect([]Point{{100, 50}, {-20, 60}, {300, 40}}, 3)
	want := Rect{Left: -21, Top: 39, W: 323, H: 23}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

func validJSON() string {
	return `{"game_window_title":"Roblox","points":[[1,2]],"green":"#21C638","red":"#EE291E",
	"tolerance":30,"sample_box":3,"poll_ms":10}`
}

func TestConfigValid(t *testing.T) {
	cfg, err := ParseConfig([]byte(validJSON()))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PressHold != 20*time.Millisecond || cfg.RetryAfter != time.Second {
		t.Fatalf("older config without press settings should get defaults, got %v/%v", cfg.PressHold, cfg.RetryAfter)
	}
	if cfg.Poll.Milliseconds() != 10 || len(cfg.Points) != 1 || cfg.Classifier.Green != (RGB{0x21, 0xC6, 0x38}) {
		t.Fatalf("bad parse: %+v", cfg)
	}
}

func TestConfigRejectsInvalid(t *testing.T) {
	cases := map[string]string{
		"empty title":       `"game_window_title":"Roblox"`,
		"no points":         `"points":[[1,2]]`,
		"bad colour":        `"green":"#21C638"`,
		"even box":          `"sample_box":3`,
		"zero poll":         `"poll_ms":10`,
		"overlap tolerance": `"red":"#EE291E"`,
	}
	repl := map[string]string{
		"empty title":       `"game_window_title":""`,
		"no points":         `"points":[]`,
		"bad colour":        `"green":"green"`,
		"even box":          `"sample_box":4`,
		"zero poll":         `"poll_ms":0`,
		"overlap tolerance": `"red":"#25CA3C"`,
	}
	for name, old := range cases {
		bad := strings.Replace(validJSON(), old, repl[name], 1)
		if _, err := ParseConfig([]byte(bad)); err == nil {
			t.Errorf("%s: expected error", name)
		}
	}
	if _, err := ParseConfig([]byte(`{"typo_field":1}`)); err == nil {
		t.Error("unknown field: expected error")
	}
}

func TestDefaultConfigFailsUntilFilledIn(t *testing.T) {
	dir := t.TempDir()
	p := dir + "/f_trigger.json"
	if created, err := EnsureConfigFile(p); err != nil || !created {
		t.Fatalf("created=%v err=%v", created, err)
	}
	_, err := LoadConfig(p)
	if err == nil || !strings.Contains(err.Error(), "game_window_title") || !strings.Contains(err.Error(), "points") {
		t.Fatalf("default config should name the missing fields, got: %v", err)
	}
}

func TestSaveMarksKeepsOtherSettingsAndValidates(t *testing.T) {
	p := t.TempDir() + "/f_trigger.json"
	custom := strings.Replace(validJSON(), `"tolerance":30`, `"tolerance":22`, 1)
	if err := os.WriteFile(p, []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	marks := []Point{{812, 540}, {976, 519}, {1142, 540}}
	if err := SaveMarks(p, "Roblox", marks); err != nil {
		t.Fatal(err)
	}
	cfg, err := LoadConfig(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GameWindowTitle != "Roblox" || len(cfg.Points) != 3 || cfg.Points[1] != (Point{976, 519}) || cfg.Classifier.Tolerance != 22 {
		t.Fatalf("unexpected config after save: %+v", cfg)
	}
	if err := SaveMarks(p, "Roblox", nil); err == nil {
		t.Fatal("saving zero marks must fail")
	}
}

func TestSaveMarksOnFreshDefaultFile(t *testing.T) {
	p := t.TempDir() + "/f_trigger.json"
	if _, err := EnsureConfigFile(p); err != nil {
		t.Fatal(err)
	}
	if err := SaveMarks(p, "Roblox", []Point{{1, 2}}); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(p); err != nil {
		t.Fatal(err)
	}
}
