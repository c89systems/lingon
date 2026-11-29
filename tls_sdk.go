package lingon

import (
	"context"
	"os"

	"pkt.systems/lingon/internal/tlsmgr"
	"pkt.systems/pslog"
)

// TLSNew creates a local CA and a server certificate signed by it. It returns
// an error if a CA or server certificate already exists in dir.
func TLSNew(ctx context.Context, dir, hostname string, logger pslog.Logger) error {
	return tlsmgr.GenerateAll(ctx, dir, hostname, logger)
}

// TLSNewCA creates a local CA in dir. It returns an error if one already exists.
func TLSNewCA(ctx context.Context, dir string, logger pslog.Logger) error {
	return tlsmgr.GenerateCA(ctx, dir, logger)
}

// TLSNewServer creates a server certificate signed by the existing CA in dir.
// It returns an error if a server certificate already exists there.
func TLSNewServer(ctx context.Context, dir, hostname string, logger pslog.Logger) error {
	return tlsmgr.GenerateServerCert(ctx, dir, hostname, logger)
}

// TLSExportCA writes dir's PEM-encoded CA certificate to output. The caller
// retains ownership of the file.
func TLSExportCA(dir string, output *os.File) error {
	return tlsmgr.ExportCA(dir, output)
}
