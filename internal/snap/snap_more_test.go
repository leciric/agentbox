package snap

import (
	"bytes"
	"context"
	"errors"
	"image"
	"os"
	"slices"
	"strings"
	"testing"
)

type tools = map[string]func([]string) ([]byte, error)

func TestDesktopDetection(t *testing.T) {
	t.Parallel()
	cases := []struct {
		goos string
		vars map[string]string
		want string
	}{
		{"darwin", nil, "mac"},
		{"linux", map[string]string{"HYPRLAND_INSTANCE_SIGNATURE": "x", "SWAYSOCK": "y"}, "hyprland"},
		{"linux", map[string]string{"SWAYSOCK": "/run/sway"}, "sway"},
		{"linux", map[string]string{"XDG_CURRENT_DESKTOP": "KDE"}, "kde"},
		{"linux", map[string]string{"XDG_CURRENT_DESKTOP": "ubuntu:GNOME"}, "gnome"},
		{"linux", map[string]string{"DISPLAY": ":0"}, "x11"},
		{"linux", map[string]string{"DISPLAY": ":0", "WAYLAND_DISPLAY": "w"}, "screen"},
		{"linux", nil, "screen"},
	}
	for _, c := range cases {
		e := Env{GOOS: c.goos, Getenv: func(k string) string { return c.vars[k] }}
		if got := e.Desktop(); got != c.want {
			t.Errorf("%s %v: Desktop = %q, want %q", c.goos, c.vars, got, c.want)
		}
	}
}

func TestTakeSwayWindow(t *testing.T) {
	t.Parallel()
	shot := pngBytes(3, 3)
	tree := `{"type":"root","nodes":[{"type":"output","nodes":[{"type":"con","focused":true,"name":"vim","pid":7,"app_id":"foot","rect":{"x":10,"y":20,"width":300,"height":200}}]}]}`
	env, ran := fakeEnv(t, map[string]string{"SWAYSOCK": "s"}, tools{
		"swaymsg": func([]string) ([]byte, error) { return []byte(tree), nil },
		"grim":    func([]string) ([]byte, error) { return shot, nil },
	})
	c, err := Take(context.Background(), env, false)
	if err != nil {
		t.Fatal(err)
	}
	if !c.Window || c.App != "foot" || c.Title != "vim" || c.PID != 7 {
		t.Errorf("capture = %+v", c)
	}
	if !slices.Contains(*ran, "grim -g 10,20 300x200 -") {
		t.Errorf("ran %q", *ran)
	}
}

func TestParseErrors(t *testing.T) {
	t.Parallel()
	for name, in := range map[string]string{
		"not json":  "nope",
		"empty":     "{}",
		"short at":  `{"at":[1],"size":[2,2]}`,
		"zero size": `{"at":[1,1],"size":[0,5]}`,
		"negative":  `{"at":[1,1],"size":[5,-1]}`,
	} {
		if _, err := parseHyprland([]byte(in)); err == nil {
			t.Errorf("parseHyprland(%s) accepted", name)
		}
	}
	if _, err := parseSway([]byte("nope")); err == nil {
		t.Error("parseSway accepted garbage")
	}
	if _, err := parseSway([]byte(`{"type":"root","nodes":[{"type":"con","focused":false}]}`)); err == nil {
		t.Error("parseSway found a focus that isn't there")
	}
	// A floating, focused XWayland window names its class, not an app id.
	w, err := parseSway([]byte(`{"floating_nodes":[{"type":"floating_con","focused":true,"name":"t","window_properties":{"Class":"Gimp"}}]}`))
	if err != nil || w.app != "Gimp" {
		t.Errorf("floating window: %+v, %v", w, err)
	}
}

func TestToFileFailures(t *testing.T) {
	t.Parallel()
	shot := pngBytes(2, 2)
	// KDE: the tool succeeds but writes nothing.
	env, _ := fakeEnv(t, map[string]string{"XDG_CURRENT_DESKTOP": "KDE"}, tools{
		"spectacle": func([]string) ([]byte, error) { return nil, nil },
	})
	_, err := Take(context.Background(), env, false)
	if err == nil || !strings.Contains(err.Error(), "wrote no picture") {
		t.Errorf("a tool that wrote nothing: %v", err)
	}
	// KDE window works through a file.
	env.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		return nil, os.WriteFile(args[len(args)-1], shot, 0o600)
	}
	c, err := Take(context.Background(), env, false)
	if err != nil || !c.Window || !bytes.Equal(c.Image, shot) {
		t.Errorf("KDE window: %+v, %v", c, err)
	}
	if left, _ := os.ReadDir(env.TempDir); len(left) != 0 {
		t.Errorf("%d temp files left behind", len(left))
	}
}

func TestTakeMacAndScreencapture(t *testing.T) {
	t.Parallel()
	shot := pngBytes(2, 2)
	env, ran := fakeEnv(t, nil, tools{
		"osascript": func([]string) ([]byte, error) { return []byte("Safari\nApple\n"), nil },
		"screencapture": func(args []string) ([]byte, error) {
			return nil, os.WriteFile(args[len(args)-1], shot, 0o600)
		},
	})
	env.GOOS = "darwin"
	c, err := Take(context.Background(), env, false)
	if err != nil {
		t.Fatal(err)
	}
	if c.Window || c.Desktop != "mac" || c.App != "Safari" || c.Title != "Apple" || !bytes.Equal(c.Image, shot) || c.MimeType != "image/png" {
		t.Errorf("capture = %+v (ran %q)", c, *ran)
	}
}

func TestScreenReportsEveryToolsFailure(t *testing.T) {
	t.Parallel()
	env, _ := fakeEnv(t, map[string]string{"WAYLAND_DISPLAY": "w"}, tools{
		"grim": func([]string) ([]byte, error) { return nil, errors.New("compositor refused") },
		"maim": func([]string) ([]byte, error) { return nil, nil }, // succeeds with nothing
	})
	_, err := Take(context.Background(), env, true)
	if err == nil || !strings.Contains(err.Error(), "compositor refused") || !strings.Contains(err.Error(), "the screen couldn't be captured") {
		t.Errorf("err = %v", err)
	}
	// Window and screen both failing say both.
	env2, _ := fakeEnv(t, map[string]string{"SWAYSOCK": "s"}, tools{
		"swaymsg": func([]string) ([]byte, error) { return nil, errors.New("no socket") },
	})
	_, err = Take(context.Background(), env2, false)
	if err == nil || !strings.Contains(err.Error(), "no socket") || !strings.Contains(err.Error(), "or the screen") {
		t.Errorf("both failing: %v", err)
	}
}

func TestX11SkipsGrimAndFallsBackToMaim(t *testing.T) {
	t.Parallel()
	shot := pngBytes(2, 2)
	env, ran := fakeEnv(t, map[string]string{"DISPLAY": ":0"}, tools{
		"grim": func([]string) ([]byte, error) { return shot, nil },
		"maim": func([]string) ([]byte, error) { return shot, nil },
	})
	c, err := Take(context.Background(), env, true)
	if err != nil || !bytes.Equal(c.Image, shot) {
		t.Fatalf("%+v, %v", c, err)
	}
	for _, r := range *ran {
		if strings.HasPrefix(r, "grim") {
			t.Errorf("grim was run on X11: %q", *ran)
		}
	}
}

func TestFitErrors(t *testing.T) {
	t.Parallel()
	c := &Capture{Image: []byte("not a picture, and bigger than the limit")}
	if err := Fit(c, 5); err == nil || !strings.Contains(err.Error(), "isn't a picture") {
		t.Errorf("Fit(garbage) = %v", err)
	}
	big := pngBytes(64, 64)
	c = &Capture{Image: big, MimeType: "image/png"}
	if err := Fit(c, 1); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("Fit(impossible limit) = %v", err)
	}
	small := &Capture{Image: []byte("tiny"), MimeType: "image/png"}
	if err := Fit(small, 100); err != nil || small.MimeType != "image/png" {
		t.Errorf("Fit(under limit) = %v, %q", err, small.MimeType)
	}
}

func TestShrinkKeepsAtLeastOnePixel(t *testing.T) {
	t.Parallel()
	src := image.NewRGBA(image.Rect(0, 0, 4, 2))
	if got := shrink(src, 1); got != image.Image(src) {
		t.Error("scale 1 copied the picture")
	}
	if b := shrink(src, 0.01).Bounds(); b.Dx() != 1 || b.Dy() != 1 {
		t.Errorf("bounds = %v", b)
	}
}

func TestLastLineAndSystemRun(t *testing.T) {
	t.Parallel()
	if got := lastLine("a\nb\n\n"); got != "b" {
		t.Errorf("lastLine = %q", got)
	}
	env := System("linux")
	if env.GOOS != "linux" || env.TempDir == "" {
		t.Errorf("System = %+v", env)
	}
	if _, err := env.Run(context.Background(), "sh", "-c", "echo oops 1>&2; echo more 1>&2; exit 3"); err == nil || !strings.Contains(err.Error(), "more") {
		t.Errorf("failing command: %v", err)
	}
	out, err := env.Run(context.Background(), "sh", "-c", "printf hi")
	if err != nil || string(out) != "hi" {
		t.Errorf("echo: %q, %v", out, err)
	}
	if _, err := env.Run(context.Background(), "sh", "-c", "exit 1"); err == nil {
		t.Error("silent failure not reported")
	}
}
