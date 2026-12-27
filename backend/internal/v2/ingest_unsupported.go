//go:build !linux && !darwin

package v2

import (
	"context"
	"os"
)

func openApprovedFile(*os.Root, string, int64, int64, int64, int64) (*os.File, error) {
	return nil, ErrIngestUnavailable
}

func (s *AdminStore) scanIngest(context.Context, string, bool, map[string]bool, *IngestResult) ([]ingestFile, error) {
	return nil, ErrIngestUnavailable
}
func (s *AdminStore) AdmitDownload(context.Context, string, string, bool, func(*os.File) error) (string, string, error) {
	return "", "", ErrIngestUnavailable
}
func (s *AdminStore) IngestDownload(context.Context, string, string, func(*os.File) error) (string, string, error) {
	return "", "", ErrIngestUnavailable
}
func (s *AdminStore) DownloadDirMatches(context.Context, string, string) bool { return false }
