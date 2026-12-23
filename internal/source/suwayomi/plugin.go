package suwayomi

import (
	"cmp"
	"context"
	"encoding/base64"
	"fmt"

	"github.com/kinabcd/lorek/pkg/plugin"
	"github.com/kinabcd/lorek/pkg/source"
)

// defaultURL is where Suwayomi listens unless set otherwise.
const defaultURL = "http://localhost:4567"

// Plugin serves Suwayomi servers as a source plugin (setting source: suwayomi).
var Plugin = plugin.Plugin{
	Name: "Suwayomi",
	Settings: []plugin.Field{
		{Key: "url", Label: "位址", Type: plugin.FieldURL, Required: true, Default: defaultURL, Placeholder: defaultURL},
		{Key: "username", Label: "帳號（Basic auth，選填）", Type: plugin.FieldText},
		{Key: "password", Label: "密碼", Type: plugin.FieldPassword},
	},
	Open: func(ctx context.Context, instance string, settings map[string]string) (source.Online, error) {
		s, err := New(instance, instance, cmp.Or(settings["url"], defaultURL), settings["username"], settings["password"])
		if err != nil {
			return nil, fmt.Errorf("%w: %v", source.ErrInvalid, err)
		}
		return s, nil
	},
}

var _ plugin.Locator = (*Source)(nil)

// CoverBlob lets Lorek download the thumbnail from the server itself.
func (s *Source) CoverBlob(ctx context.Context, id string) (*plugin.Blob, error) {
	n, err := mangaID(id)
	if err != nil {
		return nil, err
	}
	return s.blob(fmt.Sprintf("/api/v1/manga/%d/thumbnail", n))
}

// PageBlob lets Lorek download the page from the server itself.
func (s *Source) PageBlob(ctx context.Context, sid, bid, uid string, index int) (*plugin.Blob, error) {
	urls, err := s.pageURLs(ctx, sid, bid, uid)
	if err != nil {
		return nil, err
	}
	if index < 0 || index >= len(urls) {
		return nil, source.ErrNotFound
	}
	return s.blob(urls[index])
}

func (s *Source) blob(path string) (*plugin.Blob, error) {
	addr, err := s.address(path)
	if err != nil {
		return nil, err
	}
	b := &plugin.Blob{URL: addr}
	if s.user != "" {
		b.Headers = map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(s.user+":"+s.pass))}
	}
	return b, nil
}
