package txtape

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"strings"
	"testing"
)

// hexdumpGoldens pairs content with the output of "hexdump -C" for it, as
// captured from util-linux hexdump.
var hexdumpGoldens = []struct {
	name string
	data []byte
	dump string
}{
	{
		name: "empty",
		data: nil,
		dump: "",
	},
	{
		name: "short line",
		data: []byte("Hello.\n"),
		dump: "00000000  48 65 6c 6c 6f 2e 0a                              |Hello..|\n" +
			"00000007\n",
	},
	{
		name: "one full line",
		data: make([]byte, 16),
		dump: "00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n" +
			"00000010\n",
	},
	{
		name: "squeezed to the end",
		data: []byte("0123456789abcdef0123456789abcdef"),
		dump: "00000000  30 31 32 33 34 35 36 37  38 39 61 62 63 64 65 66  |0123456789abcdef|\n" +
			"*\n" +
			"00000020\n",
	},
	{
		name: "squeezed before a short line",
		data: make([]byte, 70),
		dump: "00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n" +
			"*\n" +
			"00000040  00 00 00 00 00 00                                 |......|\n" +
			"00000046\n",
	},
	{
		name: "squeeze ends at a different line",
		data: slices.Concat(make([]byte, 32), []byte("abc"), make([]byte, 32)),
		dump: "00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n" +
			"*\n" +
			"00000020  61 62 63 00 00 00 00 00  00 00 00 00 00 00 00 00  |abc.............|\n" +
			"00000030  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n" +
			"00000040  00 00 00                                          |...|\n" +
			"00000043\n",
	},
	{
		name: "boot sector signature",
		data: slices.Concat(make([]byte, 510), []byte{0x55, 0xaa}),
		dump: "00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n" +
			"*\n" +
			"000001f0  00 00 00 00 00 00 00 00  00 00 00 00 00 00 55 aa  |..............U.|\n" +
			"00000200\n",
	},
}

// TestEncodeHexdump checks that encodeHexdump writes what "hexdump -C" prints.
func TestEncodeHexdump(t *testing.T) {
	for _, tt := range hexdumpGoldens {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(encodeHexdump(tt.data)); got != tt.dump {
				t.Errorf("encodeHexdump mismatch\ngot:\n%s\nwant:\n%s", got, tt.dump)
			}
		})
	}
}

// TestDecodeHexdump checks that decodeHexdump reads what "hexdump -C" prints.
func TestDecodeHexdump(t *testing.T) {
	for _, tt := range hexdumpGoldens {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeHexdump([]byte(tt.dump), 1, defaultHexdumpLimit)
			if err != nil {
				t.Fatalf("decodeHexdump: %v", err)
			}
			if !bytes.Equal(got, tt.data) {
				t.Errorf("decodeHexdump = %q, want %q", got, tt.data)
			}
		})
	}
}

// TestDecodeHexdumpVariants checks that layouts close to the one of "hexdump -C" decode as well.
func TestDecodeHexdumpVariants(t *testing.T) {
	data := []byte("The quick brown fox jumps over the lazy dog.\x00\xff")
	tests := []struct {
		name string
		dump string
	}{
		{"encoding/hex.Dump output", hex.Dump(data)},
		{
			"upper case without printable column",
			"00000000 54 68 65 20 71 75 69 63 6B 20 62 72 6F 77 6E 20\n" +
				"00000010 66 6F 78 20 6A 75 6D 70 73 20 6F 76 65 72 20 74\n" +
				"00000020 68 65 20 6C 61 7A 79 20 64 6F 67 2E 00 FF\n",
		},
		{
			"indented with blank lines and stale printable column",
			"\n" +
				"  00000000  54 68 65 20 71 75 69 63  6b 20 62 72 6f 77 6e 20  |stale text here!|\n" +
				"\t00000010  66 6f 78 20 6a 75 6d 70  73 20 6f 76 65 72 20 74  |fox jumps over t|\n" +
				"\n" +
				"00000020  68 65 20 6c 61 7a 79 20  64 6f 67 2e 00 ff        |he lazy dog...|\n" +
				"0000002e\n" +
				"\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := decodeHexdump([]byte(tt.dump), 1, defaultHexdumpLimit)
			if err != nil {
				t.Fatalf("decodeHexdump: %v", err)
			}
			if !bytes.Equal(got, data) {
				t.Errorf("decodeHexdump = %q, want %q", got, data)
			}
		})
	}
}

// TestDecodeHexdumpErrors checks that inconsistent dumps are rejected on the offending line.
func TestDecodeHexdumpErrors(t *testing.T) {
	const zeros = "00000000  00 00 00 00 00 00 00 00  00 00 00 00 00 00 00 00  |................|\n"
	tests := []struct {
		name     string
		dump     string
		limit    int
		wantLine int
		wantErr  string
	}{
		{"squeeze first", "*\n", 0, 1, `"*" line before any bytes`},
		{"consecutive squeezes", zeros + "*\n*\n00000040\n", 0, 3, `consecutive "*" lines`},
		{"squeeze at the end", zeros + "*\n\n", 0, 2, `"*" line needs a following offset line`},
		{"squeeze by partial lines", zeros + "*\n00000018\n", 0, 3, "does not follow"},
		{"squeeze backwards", zeros + "*\n00000010\n", 0, 3, "does not follow"},
		{"offset gap", zeros + "00000020  00\n", 0, 2, "offset 00000020, want 00000010"},
		{"offset overlap", zeros + "00000008  00\n", 0, 2, "offset 00000008, want 00000010"},
		{"wrong final offset", zeros + "00000011\n", 0, 2, "offset 00000011, want 00000010"},
		{
			"content after the end", zeros + "00000010\n00000010  00\n",
			0, 3, "content after the final offset line",
		},
		{"invalid offset", "0000000g  00\n", 0, 1, `invalid offset "0000000g"`},
		{"xxd layout", "00000000: 4865 6c6c 6f0a  Hello.\n", 0, 1, `invalid offset "00000000:"`},
		{"short byte", "00000000  0 00\n", 0, 1, `invalid byte "0"`},
		{"long byte", "00000000  000\n", 0, 1, `invalid byte "000"`},
		{"signed byte", "00000000  +1\n", 0, 1, `invalid byte "+1"`},
		{"printable column without bytes", "00000000  |....|\n", 0, 1, "has no bytes"},
		{"bar before offset", "|....|\n", 0, 1, "has no offset"},
		{"limit by bytes", "00000000  00 00 00\n", 2, 1, "content exceeds 2 bytes"},
		{"limit by squeeze", zeros + "*\nfffffffffff0\n", 64, 3, "content exceeds 64 bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			limit := tt.limit
			if limit == 0 {
				limit = defaultHexdumpLimit
			}
			data, err := decodeHexdump([]byte(tt.dump), 1, limit)
			if err == nil {
				t.Fatalf("decodeHexdump = %q, want error %q", data, tt.wantErr)
			}
			var lineErr *lineError
			if !errors.As(err, &lineErr) {
				t.Fatalf("decodeHexdump error %v names no line", err)
			}
			if errors.Unwrap(lineErr) == nil {
				t.Errorf("decodeHexdump error %q does not unwrap to its cause", err)
			}
			if lineErr.line != tt.wantLine {
				t.Errorf("decodeHexdump error %q on line %d, want line %d",
					err, lineErr.line, tt.wantLine)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("decodeHexdump error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}
