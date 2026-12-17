package testkit

import (
	"io"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// Screen runs a terminal UI without a terminal. The test presses keys and
// reads what a person would see.
type Screen struct {
	t       testing.TB
	program *tea.Program
	ended   chan struct{}

	mu      sync.Mutex
	content string
}

// NewScreen starts the UI in a terminal of this size, and ends it with the
// test. The terminal has no colours unless an option says so.
func NewScreen(t testing.TB, model tea.Model, width, height int, options ...tea.ProgramOption) *Screen {
	t.Helper()
	s := &Screen{t: t, ended: make(chan struct{})}
	s.program = tea.NewProgram(recorder{model, s}, append([]tea.ProgramOption{
		tea.WithInput(nil), tea.WithOutput(io.Discard), tea.WithoutSignalHandler(), tea.WithWindowSize(width, height),
	}, options...)...)
	go func() {
		defer close(s.ended)
		if _, err := s.program.Run(); err != nil {
			t.Errorf("the UI ended with: %v", err)
		}
	}()
	t.Cleanup(func() {
		s.program.Quit()
		<-s.ended
		if t.Failed() {
			t.Logf("last screen:\n%s", s.Text())
		}
	})
	return s
}

// recorder keeps the last screen that the model drew.
type recorder struct {
	tea.Model
	screen *Screen
}

func (r recorder) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := r.Model.Update(msg)
	return recorder{model, r.screen}, cmd
}

func (r recorder) View() tea.View {
	view := r.Model.View()
	r.screen.mu.Lock()
	defer r.screen.mu.Unlock()
	r.screen.content = view.Content
	return view
}

// Styled returns the screen with its colour codes.
func (s *Screen) Styled() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.content
}

var codes = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// Text returns the screen without its colour codes.
func (s *Screen) Text() string { return codes.ReplaceAllString(s.Styled(), "") }

// Lines returns the rows of the screen, without colour codes.
func (s *Screen) Lines() []string { return strings.Split(s.Text(), "\n") }

// Line returns the first row that contains a text, or "".
func (s *Screen) Line(text string) string {
	for _, line := range s.Lines() {
		if strings.Contains(line, text) {
			return line
		}
	}
	return ""
}

// Press sends keys one by one: a character, or a name such as "enter", "esc",
// "space", "tab", "shift+tab", "up", "backspace" or "ctrl+c". When it returns, the screen
// shows what the keys changed, but not yet the result of slow work.
func (s *Screen) Press(keys ...string) {
	s.t.Helper()
	for _, key := range keys {
		name, shift := strings.CutPrefix(key, "shift+")
		name, ctrl := strings.CutPrefix(name, "ctrl+")
		message := tea.KeyPressMsg{Code: named[name]}
		if message.Code == 0 {
			if len([]rune(name)) != 1 {
				s.t.Fatalf("unknown key %q", key)
			}
			message.Code = []rune(name)[0]
			if !ctrl {
				message.Text = name
			}
		}
		if shift {
			message.Mod |= tea.ModShift
		}
		if ctrl {
			message.Mod |= tea.ModCtrl
		}
		s.send(message)
	}
}

var named = map[string]rune{
	"enter": tea.KeyEnter, "esc": tea.KeyEscape, "space": tea.KeySpace, "tab": tea.KeyTab,
	"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight,
	"backspace": tea.KeyBackspace, "pgup": tea.KeyPgUp, "pgdown": tea.KeyPgDown, "home": tea.KeyHome, "end": tea.KeyEnd,
}

// Click presses the left button on the first place that shows a text.
func (s *Screen) Click(text string) {
	s.t.Helper()
	x, y := s.find(text)
	s.send(tea.MouseClickMsg{X: x, Y: y, Button: tea.MouseLeft})
}

// Wheel turns the wheel over the first place that shows a text, down when
// turns is positive.
func (s *Screen) Wheel(text string, turns int) {
	s.t.Helper()
	x, y := s.find(text)
	button := tea.MouseWheelDown
	if turns < 0 {
		button, turns = tea.MouseWheelUp, -turns
	}
	for range turns {
		s.send(tea.MouseWheelMsg{X: x, Y: y, Button: button})
	}
}

func (s *Screen) find(text string) (x, y int) {
	s.t.Helper()
	for y, line := range s.Lines() {
		if before, _, found := strings.Cut(line, text); found {
			return len([]rune(before)), y
		}
	}
	s.t.Fatalf("nothing on the screen shows %q:\n%s", text, s.Text())
	return 0, 0
}

// Resize changes the size of the terminal.
func (s *Screen) Resize(width, height int) { s.send(tea.WindowSizeMsg{Width: width, Height: height}) }

// send returns once the message is handled and the screen is drawn again: the
// program takes a second message only after that.
func (s *Screen) send(message tea.Msg) {
	s.program.Send(message)
	s.program.Send(struct{}{})
}

// Expect waits until the screen shows every text.
func (s *Screen) Expect(texts ...string) {
	s.t.Helper()
	s.wait(func() string {
		screen := s.Text()
		for _, text := range texts {
			if !strings.Contains(screen, text) {
				return "missing " + text
			}
		}
		return ""
	})
}

// ExpectNo waits until the screen shows none of the texts.
func (s *Screen) ExpectNo(texts ...string) {
	s.t.Helper()
	s.wait(func() string {
		screen := s.Text()
		for _, text := range texts {
			if strings.Contains(screen, text) {
				return "still there: " + text
			}
		}
		return ""
	})
}

// ExpectLine waits until one row shows all these texts in this order.
func (s *Screen) ExpectLine(texts ...string) {
	s.t.Helper()
	quoted := make([]string, len(texts))
	for i, text := range texts {
		quoted[i] = regexp.QuoteMeta(text)
	}
	pattern := regexp.MustCompile(strings.Join(quoted, ".*"))
	s.wait(func() string {
		for _, line := range s.Lines() {
			if pattern.MatchString(line) {
				return ""
			}
		}
		return "no row with " + strings.Join(texts, ", then ")
	})
}

func (s *Screen) wait(problem func() string) {
	s.t.Helper()
	for deadline := time.Now().Add(Patience); ; time.Sleep(5 * time.Millisecond) {
		what := problem()
		if what == "" {
			return
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("waited %s, %s:\n%s", Patience, what, s.Text())
		}
	}
}

// WaitEnd waits until the UI ended by itself.
func (s *Screen) WaitEnd() {
	s.t.Helper()
	select {
	case <-s.ended:
	case <-time.After(Patience):
		s.t.Fatal("the UI did not end")
	}
}
