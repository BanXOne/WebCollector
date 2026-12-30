package collector

import (
	"unicode/utf8"

	"golang.org/x/net/html/charset"
)

// decodeHTML converts a page to UTF-8 using its BOM, Content-Type header or
// meta declaration.
func decodeHTML(body []byte, contentType string) (string, error) {
	encoding, name, certain := charset.DetermineEncoding(body, contentType)
	// Without a BOM or header charset, keep valid UTF-8 as is: the fallback
	// guess (windows-1252) would corrupt it. ISO-2022-JP is 7-bit, so it
	// also looks like UTF-8 and must still be decoded.
	if !certain && name != "iso-2022-jp" && utf8.Valid(body) {
		return string(body), nil
	}
	decoded, err := encoding.NewDecoder().Bytes(body)
	if err != nil {
		return "", err
	}
	return string(decoded), nil
}
