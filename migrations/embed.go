// Package migrations embute os arquivos SQL de migração no binário.
package migrations

import "embed"

// Files contém os arquivos NNNN_nome.up.sql e NNNN_nome.down.sql.
//
//go:embed *.sql
var Files embed.FS
