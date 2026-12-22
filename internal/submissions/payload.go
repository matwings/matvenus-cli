package submissions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"unicode/utf8"
)

// CanonicalJSON preserves numbers without float conversion and rejects duplicate
// fields and invalid UTF-8/surrogates rather than silently changing scientific data.
func CanonicalJSON(data []byte) ([]byte, error) {
	return canonicalJSON(data, false)
}

// FingerprintJSON retains the historical max_amount:null normalization used by old
// CLI submission journals, so an upgraded CLI can replay the same logical input and
// key without an identity conflict. It is never sent as the wire payload.
func FingerprintJSON(data []byte) ([]byte, error) {
	return canonicalJSON(data, true)
}

func canonicalJSON(data []byte, legacyMaxAmount bool) ([]byte, error) {
	if len(data) > 131072 || !utf8.Valid(data) || !json.Valid(data) {
		return nil, errors.New("invalid JSON input")
	}
	for i := 0; i < len(data); i++ {
		if data[i] != '"' {
			continue
		}
		i++
		for i < len(data) && data[i] != '"' {
			if data[i] != '\\' {
				i++
				continue
			}
			i++
			if data[i] == 'u' {
				n, _ := strconv.ParseUint(string(data[i+1:i+5]), 16, 16)
				i += 4
				if n >= 0xd800 && n <= 0xdbff {
					if i+6 >= len(data) || data[i+1] != '\\' || data[i+2] != 'u' {
						return nil, errors.New("invalid Unicode")
					}
					low, err := strconv.ParseUint(string(data[i+3:i+7]), 16, 16)
					if err != nil || low < 0xdc00 || low > 0xdfff {
						return nil, errors.New("invalid Unicode")
					}
					i += 6
				} else if n >= 0xdc00 && n <= 0xdfff {
					return nil, errors.New("invalid Unicode")
				}
			}
			i++
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	value, err := decodeValue(dec)
	if err != nil {
		return nil, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, errors.New("Job input must be an object")
	}
	if _, err = dec.Token(); err != io.EOF {
		return nil, errors.New("extra JSON input")
	}
	// quote_id defaults to null for legacy wire compatibility. New wire requests omit
	// max_amount; only the historical fingerprint normalization adds max_amount:null
	// (matching old CLI journal fingerprints) and explicit values are preserved.
	if _, ok := object["quote_id"]; !ok {
		object["quote_id"] = nil
	}
	if legacyMaxAmount {
		if _, ok := object["max_amount"]; !ok {
			object["max_amount"] = nil
		}
	}
	var encoded bytes.Buffer
	encoder := json.NewEncoder(&encoded)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(object); err != nil {
		return nil, err
	}
	result := bytes.TrimSuffix(encoded.Bytes(), []byte("\n"))
	if len(result) > 131072 {
		return nil, errors.New("normalized JSON exceeds input limit")
	}
	return result, nil
}
func decodeValue(dec *json.Decoder) (any, error) {
	token, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	switch delimiter {
	case '{':
		result := map[string]any{}
		for dec.More() {
			key, err := dec.Token()
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("invalid key")
			}
			if _, exists := result[name]; exists {
				return nil, errors.New("duplicate key")
			}
			value, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			result[name] = value
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return result, nil
	case '[':
		result := []any{}
		for dec.More() {
			value, err := decodeValue(dec)
			if err != nil {
				return nil, err
			}
			result = append(result, value)
		}
		if _, err := dec.Token(); err != nil {
			return nil, err
		}
		return result, nil
	default:
		return nil, fmt.Errorf("unexpected JSON delimiter")
	}
}
