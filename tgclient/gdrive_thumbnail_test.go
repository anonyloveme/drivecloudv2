package tgclient

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"

	"telecloud/config"
	"telecloud/database"
	"telecloud/utils"
)

func TestV1AuthenticatedDriveThumbnailAndStrictGuard(t *testing.T) {
	dir := t.TempDir()
	if err := database.InitDB("sqlite", filepath.Join(dir, "test.db"), ""); err != nil {
		t.Fatal(err)
	}
	defer database.CloseDB()
	oldThumbs := utils.ThumbsDir
	utils.ThumbsDir = dir
	defer func() { utils.ThumbsDir = oldThumbs }()
	if _, err := database.DB.Exec("INSERT INTO files (filename,path,owner,is_folder,size) VALUES ('drop','/','alice',1,0)"); err != nil {
		t.Fatal(err)
	}
	oldSem := uploadSemaphore
	uploadSemaphore = make(chan struct{}, 1)
	defer func() { uploadSemaphore = oldSem }()
	fp := filepath.Join(dir, "fixture.png")
	f, e := os.OpenFile(fp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		t.Fatal(e)
	}
	img := image.NewRGBA(image.Rect(0, 0, 640, 480))
	img.Set(15, 15, color.RGBA{200, 0, 0, 255})
	if e = png.Encode(f, img); e != nil {
		t.Fatal(e)
	}
	if e = f.Close(); e != nil {
		t.Fatal(e)
	}
	cfg := &config.Config{MaxPartSize: 1 << 20}
	guard := func(tx *database.WrappedTx) error { return nil }
	sent := 0
	send := func(ctx context.Context, r io.ReaderAt, size int64, name string, parts int, _ *config.Config, _ *parallelProgressTracker) ([]partResult, error) {
		sent++
		return []partResult{{msgID: 100 + sent, partSize: size}}, nil
	}
	id, _, e := processCompleteUploadSyncOptions(context.Background(), fp, "fixture.png", "/drop", "image/png", "", cfg, false, "alice", guard, send, true)
	if e != nil {
		t.Fatal(e)
	}
	var thumb string
	if e = database.RODB.Get(&thumb, "SELECT thumb_path FROM files WHERE id=?", id); e != nil {
		t.Fatal(e)
	}
	h, e := os.Open(thumb)
	if e != nil {
		t.Fatal(e)
	}
	c, e := jpeg.DecodeConfig(h)
	h.Close()
	if e != nil || c.Width != 320 || c.Height != 240 {
		t.Fatalf("thumbnail %v %v", c, e)
	}
	if _, _, e = processCompleteUploadSyncOptions(context.Background(), fp, "fixture.png", "/drop", "image/png", "", cfg, false, "alice", guard, send, true); !errors.Is(e, ErrDriveImportNameConflict) || sent != 1 {
		t.Fatalf("strict conflict %v sends=%d", e, sent)
	}
	anon, _, e := processCompleteUploadSync(context.Background(), fp, "anon.png", "/drop", "image/png", "", cfg, false, "alice", guard, send)
	if e != nil {
		t.Fatal(e)
	}
	var n int
	if e = database.RODB.Get(&n, "SELECT COUNT(*) FROM files WHERE id=? AND thumb_path IS NULL", anon); e != nil || n != 1 {
		t.Fatal("anonymous thumb generated", e)
	}
	if _, _, e = processCompleteUploadSyncOptions(context.Background(), fp, "revoked.png", "/drop", "image/png", "", cfg, false, "alice", func(*database.WrappedTx) error { return errors.New("revoked") }, send, true); e == nil || sent != 2 {
		t.Fatal("revoked transfer permitted")
	}
}
