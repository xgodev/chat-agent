package gcs

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/xgodev/boost/model/errors"

	"github.com/xgodev/chat-agent/internal/pkg/client/google"
	"github.com/xgodev/chat-agent/internal/pkg/client/google/googletest"
	"github.com/xgodev/chat-agent/internal/pkg/domain/model/entity"
)

func TestNew(t *testing.T) {
	command := &entity.Command{Name: "t"}
	p, err := New(&google.Options{Bucket: "b"}, command)
	require.NoError(t, err)
	assert.Nil(t, p)
	googletest.Credentials(t, false)
	p, err = New(&google.Options{Bucket: "b", ChatServiceAccount: "chat@p"}, command)
	require.NoError(t, err)
	s := p.(*service)
	assert.Equal(t, "/b/t", s.folder)
	assert.Equal(t, "chat@p", s.signer)
	assert.Len(t, s.newID(), 32)
	assert.NotEqual(t, s.newID(), s.newID())
	googletest.Credentials(t, true)
	_, err = New(&google.Options{Bucket: "b", ImageSigner: "signer@p"}, command)
	assert.Error(t, err)
}

func fake(t *testing.T, replies ...googletest.Reply) (*service, *googletest.API) {
	api := googletest.Serve(t, replies...)
	return &service{api: api.Client(), storage: api.Server.URL, iam: api.Server.URL + "/iam", folder: "/b/t",
		signer: "signer@p", now: func() time.Time { return time.Date(2026, 12, 6, 9, 30, 0, 0, time.UTC) },
		newID: func() string { return "id" }}, api
}

const signed = `{"signedBlob": "` + "AQI=" + `"}`

func TestImage(t *testing.T) {
	s, api := fake(t, googletest.Reply{}, googletest.Reply{Body: signed})
	link, err := s.Image(context.Background(), "ana", []byte("png"))
	require.NoError(t, err)
	path := "/" + google.UserFolder("b/t", "ana") + "/images/id.png"
	assert.Equal(t, http.MethodPut, api.Calls[0].Method)
	assert.Equal(t, path, api.Calls[0].URL)
	assert.Equal(t, "image/png", api.Calls[0].Header.Get("Content-Type"))
	assert.Equal(t, "/iam/signer@p:signBlob", api.Calls[1].URL)
	query := "X-Goog-Algorithm=GOOG4-RSA-SHA256&X-Goog-Credential=signer%40p%2F20261206%2Fauto%2Fstorage%2Fgoog4_request" +
		"&X-Goog-Date=20261206T093000Z&X-Goog-Expires=604800&X-Goog-SignedHeaders=host"
	assert.Equal(t, "https://"+Host+path+"?"+query+"&X-Goog-Signature=0102", link)

	var blob struct{ Payload []byte }
	require.NoError(t, json.Unmarshal([]byte(api.Calls[1].Body), &blob))
	lines := strings.Split(string(blob.Payload), "\n")
	assert.Equal(t, []string{Algorithm, "20261206T093000Z", "20261206/auto/storage/goog4_request"}, lines[:3])
	assert.Len(t, lines[3], 64)
}

func TestFile(t *testing.T) {
	s, api := fake(t, googletest.Reply{}, googletest.Reply{Body: signed})
	_, err := s.File(context.Background(), "ana", "a b.csv", []byte("x"))
	require.NoError(t, err)
	assert.Equal(t, "/"+google.UserFolder("b/t", "ana")+"/files/id/a%20b.csv", api.Calls[0].URL)
	assert.Equal(t, "text/csv; charset=utf-8", api.Calls[0].Header.Get("Content-Type"))
	s, api = fake(t, googletest.Reply{}, googletest.Reply{Body: signed})
	_, err = s.File(context.Background(), "ana", "blob", []byte("x"))
	require.NoError(t, err)
	assert.Equal(t, "application/octet-stream", api.Calls[0].Header.Get("Content-Type"))
}

func TestFailures(t *testing.T) {
	ctx := context.Background()
	s, _ := fake(t, googletest.Reply{Status: http.StatusForbidden})
	_, err := s.Image(ctx, "ana", nil)
	assert.True(t, errors.IsInternal(err))
	assert.ErrorContains(t, err, "GCS: HTTP 403")
	s, _ = fake(t, googletest.Reply{}, googletest.Reply{Status: http.StatusForbidden})
	_, err = s.Image(ctx, "ana", nil)
	assert.ErrorContains(t, err, "HTTP 403")
	s, _ = fake(t, googletest.Reply{}, googletest.Reply{Body: "nope"})
	_, err = s.Image(ctx, "ana", nil)
	assert.ErrorContains(t, err, "invalid signBlob answer")
	s.api, s.storage = googletest.Down(t), "http://127.0.0.1:1"
	_, err = s.Image(ctx, "ana", nil)
	assert.ErrorContains(t, err, "GCS unreachable")
}
