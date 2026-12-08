package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"
)

// fileConfig is the on-disk JSON shape.
type fileConfig struct {
	GameWindowTitle string   `json:"game_window_title"`
	Points          [][2]int `json:"points"`
	Green           string   `json:"green"`
	Red             string   `json:"red"`
	Tolerance       int      `json:"tolerance"`
	SampleBox       int      `json:"sample_box"`
	PollMs          int      `json:"poll_ms"`
	PressHoldMs     int      `json:"press_hold_ms"`
	RetryAfterMs    int      `json:"retry_after_ms"`
}

// Config is the validated runtime configuration.
type Config struct {
	GameWindowTitle string
	Points          []Point
	Classifier      Classifier
	SampleBox       int
	Poll            time.Duration
	PressHold       time.Duration
	RetryAfter      time.Duration
}

func defaultFileConfig() fileConfig {
	return fileConfig{
		GameWindowTitle: "",
		Points:          [][2]int{},
		Green:           "#21C638",
		Red:             "#EE291E",
		Tolerance:       30,
		SampleBox:       3,
		PollMs:          10,
		PressHoldMs:     20,
		RetryAfterMs:    1000,
	}
}

// ParseConfig strictly decodes and validates. All problems are reported together.
func ParseConfig(data []byte) (Config, error) {
	fc := defaultFileConfig() // fields missing from older files keep their defaults
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&fc); err != nil {
		return Config{}, fmt.Errorf("invalid JSON: %w", err)
	}

	var errs []error
	if fc.GameWindowTitle == "" {
		errs = append(errs, errors.New(`"game_window_title" is empty: set it to part of the game's window title (probe mode shows it). F is only ever sent while that window is focused`))
	}
	if len(fc.Points) == 0 || len(fc.Points) > 16 {
		errs = append(errs, errors.New(`"points" needs 1-16 [x, y] spots on the button's solid body (use probe mode to find them)`))
	}
	green, err := ParseHex(fc.Green)
	if err != nil {
		errs = append(errs, fmt.Errorf(`"green": %w`, err))
	}
	red, err := ParseHex(fc.Red)
	if err != nil {
		errs = append(errs, fmt.Errorf(`"red": %w`, err))
	}
	if fc.Tolerance < 0 || fc.Tolerance > 128 {
		errs = append(errs, errors.New(`"tolerance" must be 0-128`))
	}
	if fc.SampleBox < 1 || fc.SampleBox > 15 || fc.SampleBox%2 == 0 {
		errs = append(errs, errors.New(`"sample_box" must be an odd number 1-15`))
	}
	if fc.PollMs < 1 || fc.PollMs > 1000 {
		errs = append(errs, errors.New(`"poll_ms" must be 1-1000`))
	}
	if fc.PressHoldMs < 10 || fc.PressHoldMs > 2000 {
		errs = append(errs, errors.New(`"press_hold_ms" must be 10-2000`))
	}
	if fc.RetryAfterMs < 300 || fc.RetryAfterMs > 10000 {
		errs = append(errs, errors.New(`"retry_after_ms" must be 300-10000`))
	}
	if fc.PressHoldMs >= fc.RetryAfterMs {
		errs = append(errs, errors.New(`"press_hold_ms" must be shorter than "retry_after_ms"`))
	}
	if len(errs) == 0 && Matches(green, red, fc.Tolerance) {
		errs = append(errs, errors.New(`"green" and "red" overlap at this "tolerance"; lower it`))
	}
	if len(errs) > 0 {
		return Config{}, errors.Join(errs...)
	}

	pts := make([]Point, len(fc.Points))
	for i, p := range fc.Points {
		pts[i] = Point{X: p[0], Y: p[1]}
	}
	return Config{
		GameWindowTitle: fc.GameWindowTitle,
		Points:          pts,
		Classifier:      Classifier{Green: green, Red: red, Tolerance: fc.Tolerance},
		SampleBox:       fc.SampleBox,
		Poll:            time.Duration(fc.PollMs) * time.Millisecond,
		PressHold:       time.Duration(fc.PressHoldMs) * time.Millisecond,
		RetryAfter:      time.Duration(fc.RetryAfterMs) * time.Millisecond,
	}, nil
}

// EnsureConfigFile writes a default config if none exists. Returns true if it created one.
func EnsureConfigFile(path string) (bool, error) {
	if _, err := os.Stat(path); err == nil {
		return false, nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	data, err := json.MarshalIndent(defaultFileConfig(), "", "  ")
	if err != nil {
		return false, err
	}
	return true, os.WriteFile(path, append(data, '\n'), 0o644)
}

// SaveMarks stores the marked spots and game window title, keeping every other setting.
// The result is validated before it replaces the existing file.
func SaveMarks(path, title string, marks []Point) error {
	fc := defaultFileConfig()
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&fc); err != nil {
			return fmt.Errorf("%s is not valid JSON (delete it to start fresh): %w", path, err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	fc.GameWindowTitle = title
	fc.Points = make([][2]int, len(marks))
	for i, m := range marks {
		fc.Points[i] = [2]int{m.X, m.Y}
	}
	out, err := json.MarshalIndent(fc, "", "  ")
	if err != nil {
		return err
	}
	if _, err := ParseConfig(out); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func LoadConfig(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, err
	}
	cfg, err := ParseConfig(data)
	if err != nil {
		return Config{}, fmt.Errorf("%s:\n%w", path, err)
	}
	return cfg, nil
}
