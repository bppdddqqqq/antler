package transport

import (
	"bytes"
	"mime/multipart"
)

// Multipart is a multipart/form-data body, the one request body Send accepts
// that is not a JSON document.
//
// It exists for a file upload -- Jira takes an attachment as a form with one
// "file" part per file -- and it is a value rather than a reader for the same
// reason every other body is: internal/write has to print what it is about to
// send before it sends it, and a reader cannot be looked at twice. The bytes
// are never printed; the dry-run line names each file and its size.
//
// Header is what the adapter's server insists on beyond the body, such as
// Jira's X-Atlassian-Token. It is applied BEFORE the credential, the Accept
// and the Content-Type, so it can add a header and never replace one of
// those: which credential a source sends, and what the body is labelled as,
// are decided here and nowhere else.
type Multipart struct {
	Field  string
	Files  []File
	Header map[string]string
}

// File is one part: the filename the server is told and its bytes.
type File struct {
	Name    string
	Content []byte
}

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
