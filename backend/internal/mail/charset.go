package mail

import (
	"io"
	"mime"
	"strings"

	"github.com/emersion/go-message/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/japanese"
	"golang.org/x/text/encoding/korean"
	"golang.org/x/text/encoding/simplifiedchinese"
	"golang.org/x/text/encoding/traditionalchinese"
	"golang.org/x/text/encoding/unicode"
)

func init() {
	register := func(enc encoding.Encoding, names ...string) {
		for _, n := range names {
			charset.RegisterEncoding(n, enc)
		}
	}
	register(simplifiedchinese.GB18030, "gb18030", "gbk", "gb2312", "gb_2312-80", "csgb2312", "x-gbk")
	register(traditionalchinese.Big5, "big5", "big5-hkscs", "csbig5")
	register(japanese.ISO2022JP, "iso-2022-jp", "csiso2022jp")
	register(japanese.ShiftJIS, "shift_jis", "shift-jis", "sjis", "ms_kanji")
	register(japanese.EUCJP, "euc-jp", "eucjp")
	register(korean.EUCKR, "euc-kr", "euckr", "ks_c_5601-1987")
	register(charmap.Windows1251, "windows-1251", "cp1251")
	register(charmap.Windows1252, "windows-1252", "cp1252")
	register(charmap.KOI8R, "koi8-r", "koi8r")
	register(charmap.ISO8859_1, "iso-8859-1", "latin1")
	register(unicode.UTF16(unicode.LittleEndian, unicode.UseBOM), "utf-16", "utf-16le")
	register(unicode.UTF16(unicode.BigEndian, unicode.UseBOM), "utf-16be")
}

var wordDecoder = &mime.WordDecoder{
	CharsetReader: func(cs string, input io.Reader) (io.Reader, error) {
		r, err := charset.Reader(cs, input)
		if err != nil {
			// Fall back to the raw input so an unknown charset does not fail the whole header.
			return input, nil
		}
		return r, nil
	},
}

// DecodeHeader decodes RFC 2047 encoded-words (e.g. =?GBK?B?...?=) and keeps the original value on failure.
func DecodeHeader(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || !strings.Contains(s, "=?") {
		return s
	}
	decoded, err := wordDecoder.DecodeHeader(s)
	if err != nil {
		return s
	}
	return decoded
}

// DecodeCharset converts a byte stream in the given charset to UTF-8. Empty or UTF-8 values pass through.
func DecodeCharset(cs string, r io.Reader) io.Reader {
	norm := strings.ToLower(strings.TrimSpace(cs))
	if norm == "" || norm == "utf-8" || norm == "utf8" || norm == "us-ascii" || norm == "ascii" {
		return r
	}
	decoded, err := charset.Reader(norm, r)
	if err != nil {
		return r
	}
	return decoded
}
