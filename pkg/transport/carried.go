//go:build antler_carried

package transport

import (
	"errors"
	"net/url"

	"github.com/bppdddqqqq/antler/pkg/transport/web"
)

// What a build that makes its own connections (package web) goes without. Each
// needs a hash or a random number from crypto, whose packages bring ciphers
// along, and none is worth a program carrying encryption it never uses.

func replayResponse(string, string, string, url.Values, []byte) (*web.Response, error) {
	return nil, errors.New("this build does not answer from recordings")
}

func record(_, _, _ string, _ url.Values, _ []byte, resp *web.Response) (*web.Response, error) {
	resp.Body.Close()
	return nil, errors.New("this build does not record answers")
}

func (m Multipart) encode() ([]byte, string, error) {
	return nil, "", errors.New("this build does not upload files")
}
