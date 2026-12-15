// Package strictjson checks wire data before the standard JSON decoder normalizes it.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

// Object requires a single unambiguous JSON object.
func Object(body []byte) bool {
	raw := bytes.TrimSpace(body)
	return len(raw) != 0 && raw[0] == '{' && Check(body) == nil
}

// Check rejects invalid UTF-8, repeated keys and excessive nesting before decoding.
func Check(body []byte) error {
	if !utf8.Valid(body) {
		return errors.New("invalid JSON encoding")
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.UseNumber()
	nodes := 0
	if err := consumeJSONValue(decoder, 0, &nodes); err != nil {
		return errors.New("JSON payload contains invalid or duplicate JSON keys")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return errors.New("JSON payload contains trailing JSON data")
	}
	return nil
}

func consumeJSONValue(decoder *json.Decoder, depth int, nodes *int) error {
	*nodes = *nodes + 1
	if depth > 64 || *nodes > 100000 {
		return errors.New("JSON complexity limit")
	}
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for decoder.More() {
			keyToken, err := decoder.Token()
			if err != nil {
				return err
			}
			key, ok := keyToken.(string)
			if !ok {
				return errors.New("JSON object key is not a string")
			}
			normalized := strings.ToUpper(key)
			if _, exists := seen[normalized]; exists {
				return errors.New("duplicate JSON object key")
			}
			seen[normalized] = struct{}{}
			if err := consumeJSONValue(decoder, depth+1, nodes); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim('}') {
			return errors.New("unterminated JSON object")
		}
	case '[':
		for decoder.More() {
			if err := consumeJSONValue(decoder, depth+1, nodes); err != nil {
				return err
			}
		}
		closing, err := decoder.Token()
		if err != nil || closing != json.Delim(']') {
			return errors.New("unterminated JSON array")
		}
	default:
		return errors.New("unexpected JSON delimiter")
	}
	return nil
}
