package rpc_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"webtyp.com/crud"
	"webtyp.com/files/mem"
	"webtyp.com/input"
	"webtyp.com/model"
	"webtyp.com/router"
	"webtyp.com/router/backend/mock"
	"webtyp.com/router/backend/routertest"
	"webtyp.com/rpc"
)

// photo is an entity with one file field: an image up to 1 KiB, and the type and size the server reads from the bytes.
type photo struct {
	ID, Caption, File, FileType string
	FileSize                    int64
}

func (p *photo) ModelName() string   { return "photo" }
func (p *photo) Allow() model.Action { return model.Create | model.Read }
func (p *photo) IsNil() bool         { return p == nil }
func (p *photo) Schema() []model.Field {
	return []model.Field{
		{Name: "id", Type: model.Text(), DB: &model.FieldDB{PK: true}},
		{Name: "caption", Type: model.Text()},
		{Name: "file", Type: input.ImageFile(1024)},
		{Name: "file_type", Type: model.Text(), ServerOnly: true},
		{Name: "file_size", Type: model.Int(), ServerOnly: true},
	}
}
func (p *photo) Pointers() []any { return []any{&p.ID, &p.Caption, &p.File, &p.FileType, &p.FileSize} }
func (p *photo) EncodeFields(w model.FieldWriter) {
	w.String("id", p.ID)
	w.String("caption", p.Caption)
	if p.File != "" {
		w.String("file", p.File)
		w.String("file_type", p.FileType)
		w.Int("file_size", p.FileSize)
	}
}
func (p *photo) DecodeFields(r model.FieldReader) {
	p.ID, _ = r.String("id")
	p.Caption, _ = r.String("caption")
	p.File, _ = r.String("file")
	p.FileType, _ = r.String("file_type")
	p.FileSize, _ = r.Int("file_size")
}

type photoList []*photo

func (l *photoList) Len() int                         { return len(*l) }
func (l *photoList) At(i int) model.Fielder           { return (*l)[i] }
func (l *photoList) Append() model.Fielder            { p := &photo{}; *l = append(*l, p); return p }
func (l *photoList) IsNil() bool                      { return l == nil }
func (l *photoList) EncodeFields(_ model.FieldWriter) {}
func (l *photoList) DecodeFields(_ model.FieldReader) {}

// photoStore keeps the created photos so the test can read what the server stored.
type photoStore struct{ rows []photo }

func (s *photoStore) ReadOne(rec model.Model, id string) error {
	for _, r := range s.rows {
		if r.ID == id {
			*rec.(*photo) = r
			return nil
		}
	}
	return model.NotFound("photo not found")
}
func (s *photoStore) ReadAll(func() model.Model, crud.Query, func(model.Model)) error { return nil }
func (s *photoStore) Create(rec model.Model) error {
	s.rows = append(s.rows, *rec.(*photo))
	return nil
}
func (s *photoStore) UpdateFields(model.Model, string, []string) error { return nil }
func (s *photoStore) Delete(model.Model, string) error                 { return nil }
func (s *photoStore) NewID() string                                    { return "k1" }

var photoRules = model.Rules{Create: model.HaveNoBusinessRule, Read: model.HaveNoBusinessRule}

type photoModule struct{ store *photoStore }

func (m photoModule) ModelName() string { return "album" }
func (m photoModule) Definition() model.ModuleDefinition {
	return defOf("album", model.Definition{Name: "photo", Allow: model.Create | model.Read, Rules: photoRules})
}
func (m photoModule) MountOperations(reg crud.Registry) {
	reg.AddStoredEntity(crud.StoredEntity{Model: &photo{}, NewList: func() model.ModelSlice { return &photoList{} }, Store: m.store, Rules: photoRules})
}

// SendFile over real HTTP: the fields arrive as the query, the raw file as the body, and the server stores both.
func TestSendFile_UploadsOverHTTP(t *testing.T) {
	files := mem.New()
	crud.SetDefaultFiles(files)
	t.Cleanup(func() { crud.SetDefaultFiles(nil) })
	store := &photoStore{}
	r := &mock.Router{}
	pub := []crud.Public{{Model: &photo{}, Actions: model.Create}}
	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, pub, nil, photoModule{store: store}); err != nil {
		t.Fatalf("Mount: %v", err)
	}
	caller := rpc.NewCaller(routertest.Serve(t, r).URL)
	data := make([]byte, 64)
	copy(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	var got photo
	doneCh := make(chan error, 1)
	caller.SendFile(router.Operation{Module: "album", Entity: "photo", Action: model.Create}, &photo{ID: "p1", Caption: "Knee"}, data, &got, func(err error) { doneCh <- err })
	select {
	case err := <-doneCh:
		if err != nil {
			t.Fatalf("SendFile: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}

	if got.ID != "p1" || got.Caption != "Knee" || got.FileType != "image/png" || got.FileSize != 64 {
		t.Fatalf("answered record = %+v, want p1, Knee, image/png, 64", got)
	}
	stored, err := files.ReadFile(got.File)
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatalf("file %q: err %v, equal %v", got.File, err, bytes.Equal(stored, data))
	}
}

// Only a create sends a file: any other action is refused before anything leaves.
func TestSendFile_OnlyACreate(t *testing.T) {
	var gotErr error
	rpc.NewCaller("http://unused.invalid").SendFile(router.Operation{Module: "album", Entity: "photo", Action: model.Update}, &photo{}, []byte{1}, nil, func(err error) { gotErr = err })
	e, ok := gotErr.(*rpc.Error)
	if !ok || e.Status != 0 {
		t.Fatalf("err = %v, want an *rpc.Error with Status 0", gotErr)
	}
}

// A file uploaded over HTTP comes back over HTTP: FetchFile reads the entity's file operation for the record and
// answers the raw bytes and the type the server sent.
func TestFetchFile_DownloadsOverHTTP(t *testing.T) {
	files := mem.New()
	crud.SetDefaultFiles(files)
	t.Cleanup(func() { crud.SetDefaultFiles(nil) })
	r := &mock.Router{}
	pub := []crud.Public{{Model: &photo{}, Actions: model.Create | model.Read}}
	if err := rpc.Mount(r, rpc.DefaultPrefix, nil, pub, nil, photoModule{store: &photoStore{}}); err != nil {
		t.Fatalf("Mount: %v", err)
	}
	caller := rpc.NewCaller(routertest.Serve(t, r).URL)
	data := make([]byte, 64)
	copy(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})
	sent := make(chan error, 1)
	caller.SendFile(router.Operation{Module: "album", Entity: "photo", Action: model.Create}, &photo{ID: "p1"}, data, nil, func(err error) { sent <- err })
	if err := <-sent; err != nil {
		t.Fatalf("SendFile: %v", err)
	}

	type answer struct {
		file []byte
		mime string
		err  error
	}
	got := make(chan answer, 1)
	caller.FetchFile(router.Operation{Module: "album", Entity: "photo" + crud.FileOperationSuffix, Action: model.Read}, "p1", func(file []byte, mime string, err error) {
		got <- answer{file, mime, err}
	})
	select {
	case a := <-got:
		if a.err != nil || !bytes.Equal(a.file, data) || a.mime != "image/png" {
			t.Fatalf("FetchFile = %d bytes, %q, %v; want the 64 uploaded bytes, image/png", len(a.file), a.mime, a.err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
}

// SendFileKeyed carries the queue's key as the Idempotency-Key header, the stored query as is and the file as the body.
func TestSendFileKeyed_SendsKeyQueryAndBody(t *testing.T) {
	type seen struct {
		key, query string
		body       []byte
	}
	got := make(chan seen, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- seen{r.Header.Get(router.HeaderIdempotencyKey), r.URL.RawQuery, body}
		w.Write([]byte("{}"))
	}))
	defer srv.Close()
	done := make(chan error, 1)
	rpc.NewCaller(srv.URL).SendFileKeyed(router.Operation{Module: "album", Entity: "photo", Action: model.Create},
		"m1", "caption=Knee&id=p1", []byte{1, 2, 3}, nil, func(err error) { done <- err })
	if err := <-done; err != nil {
		t.Fatalf("SendFileKeyed: %v", err)
	}
	s := <-got
	if s.key != "m1" || s.query != "caption=Knee&id=p1" || !bytes.Equal(s.body, []byte{1, 2, 3}) {
		t.Fatalf("server saw key %q query %q body %v", s.key, s.query, s.body)
	}
}

// Without a key nothing leaves: a queue must never send a file it could not deduplicate.
func TestSendFileKeyed_NeedsAKey(t *testing.T) {
	var gotErr error
	rpc.NewCaller("http://unused.invalid").SendFileKeyed(router.Operation{Module: "album", Entity: "photo", Action: model.Create}, "", "", []byte{1}, nil, func(err error) { gotErr = err })
	if e, ok := gotErr.(*rpc.Error); !ok || e.Status != 0 {
		t.Fatalf("err = %v, want an *rpc.Error with Status 0", gotErr)
	}
}
