package output

import (
	"bytes"
	"strconv"
	"unicode"
	"unicode/utf8"
)

// maxLine is how long a line may be, in bytes. A longer one is cut into
// several, so that a program that never ends its line cannot fill the memory.
const maxLine = 64 << 10

// maxParameters is far above what a colour needs.
const maxParameters = 128

// cleaner turns what a program prints into lines that any terminal can show.
// Output is not trusted: it may come from a request that a service logs. So
// nothing is copied but visible text and tabs. Colours are read, then written
// again in one form, and every other sequence is dropped.
//
// Each line stands alone: it ends without a colour, and the next one begins
// with the colours that were left open. Inside a line, a sequence always
// replaces all the colours and styles before it. So whoever cuts a line only
// has to repeat the last sequence.
type cleaner struct {
	// line is the current line, cleaned.
	line []byte
	// rewrite is true after a return to the first column. The next text then
	// replaces the line, so that a progress bar leaves its last state only.
	rewrite bool
	// wanted is the style of the next text, and written the one at the end of
	// the line.
	wanted, written style

	state      state
	parameters []byte
	// torn is the start of a character whose end did not come yet.
	torn []byte
}

type state int

const (
	ground state = iota
	// escape follows the escape character, which also ends a text sequence.
	escape
	// intermediate is inside a short sequence, such as the choice of a charset.
	intermediate
	// control is inside a sequence such as a colour or a cursor move.
	control
	// text is inside a sequence that carries a text, such as a window title.
	text
)

// feed reads a part of the output and gives each line that ends in it. The
// line is only valid during the call. cut tells that it goes on in the next.
func (c *cleaner) feed(output []byte, line func(text []byte, cut bool)) {
	if len(c.torn) > 0 {
		output = append(c.torn, output...)
		c.torn = nil
	}
	for i := 0; i < len(output); {
		b := output[i]
		// The end of a line also ends a sequence, so that a broken one cannot
		// hide all that follows.
		if b == '\n' {
			c.state = ground
			c.end(line)
			i++
			continue
		}
		switch c.state {
		case ground:
			if length := printable(output[i:]); length > 0 {
				c.print(output[i:i+length], line)
				i += length
				continue
			}
			if b >= utf8.RuneSelf {
				if !utf8.FullRune(output[i:]) {
					c.torn = bytes.Clone(output[i:])
					return
				}
				r, size := utf8.DecodeRune(output[i:])
				if !invisible(r) {
					c.print(utf8.AppendRune(nil, r), line)
				}
				i += size
				continue
			}
			switch b {
			case '\x1b':
				c.state = escape
			case '\r':
				c.rewrite = true
			case '\t':
				c.print(output[i:i+1], line)
			}
		case escape:
			c.parameters = c.parameters[:0]
			switch {
			case b == '\x1b':
			case b == '[':
				c.state = control
			case b == ']', b == 'P', b == 'X', b == '^', b == '_':
				c.state = text
			case b >= ' ' && b <= '/':
				c.state = intermediate
			default:
				c.state = ground
			}
		case intermediate:
			if b < ' ' || b > '/' {
				c.state = ground
			}
		case control:
			switch {
			case b >= ' ' && b <= '?':
				if len(c.parameters) <= maxParameters {
					c.parameters = append(c.parameters, b)
				}
			case b >= '@' && b <= '~':
				c.state = ground
				if len(c.parameters) <= maxParameters {
					c.obey(b)
				}
			default:
				// This byte does not belong to the sequence.
				c.state = ground
				continue
			}
		case text:
			switch b {
			case '\x1b':
				c.state = escape
			case '\a', '\x18', '\x1a': // the last two cancel a sequence
				c.state = ground
			}
		}
		i++
	}
}

// obey handles the few control sequences that matter for a line.
func (c *cleaner) obey(command byte) {
	parameters := string(c.parameters)
	switch command {
	case 'm':
		c.wanted = c.wanted.with(parameters)
	case 'G': // go to a column
		c.rewrite = c.rewrite || parameters == "" || parameters == "0" || parameters == "1"
	case 'K': // erase, here the whole line
		c.rewrite = c.rewrite || parameters == "2"
	}
}

func (c *cleaner) print(visible []byte, line func([]byte, bool)) {
	if c.rewrite {
		c.line, c.written, c.rewrite = c.line[:0], style{}, false
	}
	for len(visible) > 0 {
		if c.written != c.wanted {
			c.line, c.written = c.wanted.appendTo(c.line), c.wanted
		}
		room := maxLine - len(c.line)
		if len(visible) <= room {
			c.line = append(c.line, visible...)
			return
		}
		// Only plain characters come by more than one, so this never cuts
		// inside of one.
		if visible[0] < utf8.RuneSelf && room > 0 {
			c.line = append(c.line, visible[:room]...)
			visible = visible[room:]
		}
		line(c.current(), true)
		c.line, c.written = c.line[:0], style{}
	}
}

// current is the line as it is now, without a colour left open.
func (c *cleaner) current() []byte {
	if c.written == (style{}) {
		return c.line
	}
	return style{}.appendTo(c.line)
}

func (c *cleaner) end(line func([]byte, bool)) {
	line(c.current(), false)
	c.line, c.written, c.rewrite = c.line[:0], style{}, false
}

// printable returns how many characters of plain text come first.
func printable(output []byte) int {
	for i, b := range output {
		if b < ' ' || b > '~' {
			return i
		}
	}
	return len(output)
}

// invisible tells which characters are dropped: the control characters of
// eight bits, those that change the direction of the text and so could move
// what stands next to it, the line separators, and the tags, which can hide a
// text from a person and not from a program.
func invisible(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) ||
		r == '\u2028' || r == '\u2029' || r >= 0xE0000 && r <= 0xE007F
}

// style is a set of colours and attributes.
type style struct {
	// attributes has one bit for each SGR code from 1 to 9.
	attributes             uint16
	foreground, background colour
}

// colour is empty for the one of the terminal.
type colour struct {
	kind  colourKind
	value [3]uint8
}

type colourKind uint8

const (
	noColour colourKind = iota
	// basic has the SGR code of one of the 16 colours.
	basic
	indexed
	exact
)

// kept are the attributes that are shown: bold, faint, italic, underline,
// reverse and strike. Text that blinks disturbs, and concealed text hides.
const kept = 1<<1 | 1<<2 | 1<<3 | 1<<4 | 1<<7 | 1<<9

// with applies the parameters of one SGR sequence.
func (s style) with(parameters string) style {
	for _, b := range []byte(parameters) {
		if (b < '0' || b > '9') && b != ';' && b != ':' {
			return s // a private sequence, which is not about colours
		}
	}
	codes := bytes.Split([]byte(parameters), []byte(";"))
	for i := 0; i < len(codes); i++ {
		// The values of a code come after colons, or for colours as the next
		// codes.
		fields := bytes.Split(codes[i], []byte(":"))
		code := number(fields[0])
		switch {
		case code == 0:
			s = style{}
		case code == 4 && len(fields) > 1 && number(fields[1]) == 0:
			s.attributes &^= 1 << 4
		case code >= 1 && code <= 9:
			s.attributes |= 1 << code & kept
		case code == 21: // a double underline
			s.attributes |= 1 << 4
		case code == 22:
			s.attributes &^= 1<<1 | 1<<2
		case code >= 23 && code <= 29:
			s.attributes &^= 1 << (code - 20)
		case code >= 30 && code <= 37, code >= 90 && code <= 97:
			s.foreground = colour{basic, [3]uint8{uint8(code)}}
		case code == 39:
			s.foreground = colour{}
		case code >= 40 && code <= 47, code >= 100 && code <= 107:
			s.background = colour{basic, [3]uint8{uint8(code)}}
		case code == 49:
			s.background = colour{}
		case code == 38, code == 48, code == 58:
			values := fields[1:]
			if len(values) == 0 {
				values = codes[i+1:]
				values = values[:min(len(values), extent(values))]
				i += len(values)
			} else if len(values) > 4 {
				// The long form has a colour space after the kind.
				values = append(values[:1:1], values[2:]...)
			}
			if found, ok := parseColour(values); ok && code == 38 {
				s.foreground = found
			} else if ok && code == 48 {
				s.background = found
			}
		}
	}
	return s
}

// extent is how many of the next codes describe a colour.
func extent(values [][]byte) int {
	if len(values) == 0 {
		return 0
	}
	switch number(values[0]) {
	case 5:
		return 2
	case 2:
		return 4
	}
	return 1
}

func parseColour(values [][]byte) (colour, bool) {
	if len(values) < 2 || len(values) != extent(values) {
		return colour{}, false
	}
	found := colour{kind: exact}
	if len(values) == 2 {
		found.kind = indexed
	}
	for i, value := range values[1:] {
		part := number(value)
		if part > 255 {
			return colour{}, false
		}
		found.value[i] = uint8(part)
	}
	return found, true
}

// number reads digits. Nothing at all means 0, as in a terminal.
func number(digits []byte) int {
	if len(digits) == 0 {
		return 0
	}
	value, err := strconv.Atoi(string(digits))
	if err != nil {
		return 1 << 20 // too long, and no valid value
	}
	return value
}

// appendTo writes the whole style as one sequence, which starts from nothing.
func (s style) appendTo(line []byte) []byte {
	line = append(line, "\x1b[0"...)
	for code := 1; code <= 9; code++ {
		if s.attributes&(1<<code) != 0 {
			line = strconv.AppendInt(append(line, ';'), int64(code), 10)
		}
	}
	line = s.foreground.appendTo(line, ";38")
	line = s.background.appendTo(line, ";48")
	return append(line, 'm')
}

func (c colour) appendTo(line []byte, code string) []byte {
	values := c.value[:]
	switch c.kind {
	case noColour:
		return line
	case basic:
		code, values = "", values[:1]
	case indexed:
		code, values = code+";5", values[:1]
	case exact:
		code += ";2"
	}
	line = append(line, code...)
	for _, value := range values {
		line = strconv.AppendUint(append(line, ';'), uint64(value), 10)
	}
	return line
}
