//go:build !antler_carried

package transport

import (
	"bytes"
	"mime/multipart"
)

// encode writes the form and returns it with the Content-Type that names its
// boundary. The boundary is random per call, which is why nothing may compare
// two encodings byte for byte.
func (m Multipart) encode() ([]byte, string, error) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	for _, f := range m.Files {
		// CreateFormFile escapes a quote or backslash in the name, so a
		// filename cannot close its own header and forge another.
		part, err := w.CreateFormFile(m.Field, f.Name)
		if err != nil {
			return nil, "", err
		}
		if _, err := part.Write(f.Content); err != nil {
			return nil, "", err
		}
	}
	if err := w.Close(); err != nil {
		return nil, "", err
	}
	return buf.Bytes(), w.FormDataContentType(), nil
}
