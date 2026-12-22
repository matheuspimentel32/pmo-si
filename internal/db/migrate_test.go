package db

import (
	"testing"
	"testing/fstest"

	"pmo-si/migrations"
)

func TestLoadEmbeddedMigrations(t *testing.T) {
	migs, err := Load(migrations.Files)
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) == 0 || migs[0].Version != 1 || migs[0].Name != "identidade_rbac" {
		t.Fatalf("migração 0001 não encontrada: %+v", migs)
	}
}

func TestLoadRefusesMissingDown(t *testing.T) {
	fsys := fstest.MapFS{"0001_x.up.sql": {Data: []byte("SELECT 1")}}
	if _, err := Load(fsys); err == nil {
		t.Fatal("esperava erro sem arquivo de volta")
	}
}

func TestLoadRefusesGap(t *testing.T) {
	fsys := fstest.MapFS{
		"0001_a.up.sql": {Data: []byte("a")}, "0001_a.down.sql": {Data: []byte("a")},
		"0003_c.up.sql": {Data: []byte("c")}, "0003_c.down.sql": {Data: []byte("c")},
	}
	if _, err := Load(fsys); err == nil {
		t.Fatal("esperava erro com buraco na sequência")
	}
}

func TestVerifyDetectsChangedFile(t *testing.T) {
	migs, _ := Load(fstest.MapFS{
		"0001_a.up.sql": {Data: []byte("novo")}, "0001_a.down.sql": {Data: []byte("x")},
	})
	applied := []Applied{{Version: 1, Checksum: []byte("checksum antigo")}}
	if err := Verify(migs, applied); err == nil {
		t.Fatal("esperava recusa de arquivo alterado")
	}
	if err := Verify(migs, []Applied{{Version: 2, Checksum: nil}}); err == nil {
		t.Fatal("esperava recusa de versão sem arquivo")
	}
	if err := Verify(migs, []Applied{{Version: 1, Checksum: migs[0].Checksum}}); err != nil {
		t.Fatalf("não esperava erro: %v", err)
	}
}

func TestPending(t *testing.T) {
	migs := []Migration{{Version: 1}, {Version: 2}}
	p := Pending(migs, []Applied{{Version: 1}})
	if len(p) != 1 || p[0].Version != 2 {
		t.Fatalf("pendentes errados: %+v", p)
	}
}
