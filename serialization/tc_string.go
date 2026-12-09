package yserx

import (
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yaklang/javajive/internal/mutf8"
	"github.com/yaklang/javajive/internal/utils"
)

// JavaString represents a Java serialized String (TC_STRING / TC_LONGSTRING).
//
// Raw / Value contract:
//   - Raw holds the string payload bytes as they appear on the wire (Modified
//     UTF-8 for JVM-produced streams). When a parsed stream supplies exact
//     MUTF-8 bytes, Raw preserves them verbatim so re-marshaling is lossless.
//   - Value holds the decoded Go (standard UTF-8) string. For synthetic structs
//     where Raw is empty, Value is used as the source bytes.
//
// Marshal prefers Raw and falls back to Value only when Raw is empty.
type JavaString struct {
	Type        byte   `json:"type"`
	TypeVerbose string `json:"type_verbose"`
	IsLong      bool   `json:"is_long"`
	Size        uint64 `json:"size"`
	Raw         []byte `json:"raw"`
	Value       string `json:"value"`
	Handle      uint64 `json:"handle"`
}

// encodeJavaStringBytes encodes a Java string payload for the wire.
//
// Default mode (charLen <= 1) produces JVM Modified UTF-8 (MUTF-8):
//   - NUL is encoded as C0 80
//   - supplementary characters are encoded as UTF-16 surrogate pairs, each
//     surrogate as a 3-byte sequence (CESU-8 shape, which is what MUTF-8 is)
//   - non-NUL BMP / ASCII bytes are unchanged
//
// Bytes that are not valid standard UTF-8 are assumed to already be wire
// (MUTF-8 / CESU-8 / overlong) bytes and are returned verbatim so parsing then
// re-marshaling never double-encodes.
//
// Compatibility mode (charLen > 1) keeps the historical
// utils.Utf8EncodeBySpecificLength contract (forced overlong UTF-8).
func encodeJavaStringBytes(rawBytes []byte, charLen int) []byte {
	if charLen > 1 {
		return utils.Utf8EncodeBySpecificLength(rawBytes, charLen)
	}
	if len(rawBytes) == 0 {
		return []byte{}
	}
	if !utf8.Valid(rawBytes) {
		// Already wire-level bytes (e.g. C0 80, CESU-8 surrogates, lone
		// surrogates, overlong forms): do not re-encode.
		return rawBytes
	}
	return mutf8.Encode(utf16.Encode([]rune(string(rawBytes))))
}

func (s *JavaString) Marshal(cfg *MarshalContext) []byte {
	if s == nil {
		return nil
	}
	rawBytes := s.Raw
	if len(rawBytes) == 0 && len(s.Value) > 0 {
		rawBytes = []byte(s.Value)
	}
	charLen := 1
	if cfg != nil && cfg.StringCharLength > 0 {
		charLen = cfg.StringCharLength
	}
	byts := encodeJavaStringBytes(rawBytes, charLen)
	if s.IsLong {
		raw := []byte{TC_LONGSTRING}
		size := uint64(len(byts))
		if size == 0 && s.Size > 0 {
			size = s.Size
		}
		raw = append(raw, Uint64To8Bytes(size)...)
		raw = append(raw, byts...)
		return raw
	}
	if len(byts) > 0xffff {
		raw := []byte{TC_LONGSTRING}
		raw = append(raw, Uint64To8Bytes(uint64(len(byts)))...)
		raw = append(raw, byts...)
		return raw
	}
	raw := []byte{TC_STRING}
	raw = append(raw, IntTo2Bytes(len(byts))...)
	raw = append(raw, byts...)
	return raw
}

// NewJavaString 创建一个 Java 序列化的普通字符串对象(TC_STRING)
// 在 yak 中通过 java.NewJavaString 调用
// 参数:
//   - raw: 字符串内容
//
// 返回值:
//   - Java 字符串序列化对象
//
// Example:
// ```
// s = java.NewJavaString("hello")
// println(s.Value) // OUT: hello
// ```
func NewJavaString(raw string) *JavaString {
	return &JavaString{
		Type:        TC_STRING,
		TypeVerbose: tcToVerbose(TC_STRING),
		IsLong:      false,
		Size:        uint64(len(raw)),
		Raw:         []byte(raw),
		Value:       raw,
	}
}

// NewJavaLongString 创建一个 Java 序列化的长字符串对象(TC_LONGSTRING)，用于超长字符串
// 在 yak 中通过 java.NewJavaLongString 调用
// 参数:
//   - raw: 字符串内容
//
// 返回值:
//   - Java 长字符串序列化对象
//
// Example:
// ```
// s = java.NewJavaLongString("hello")
// println(s.Value) // OUT: hello
// ```
func NewJavaLongString(raw string) *JavaString {
	s := &JavaString{
		Type:        TC_LONGSTRING,
		TypeVerbose: tcToVerbose(TC_LONGSTRING),
		IsLong:      true,
		Size:        uint64(len(raw)),
		Raw:         []byte(raw),
		Value:       raw,
	}
	initTCType(s)
	return s
}
