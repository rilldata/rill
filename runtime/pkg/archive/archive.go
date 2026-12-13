package archive

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"

	"github.com/c2h5oh/datasize"
	"github.com/rilldata/rill/runtime/drivers"
	"github.com/rilldata/rill/runtime/pkg/fileutil"
	"github.com/rilldata/rill/runtime/pkg/urlutils"
)

var ignoreFileList = []string{
	"/.env",
	"/.git",
}

// Extraction limits against decompression bombs; vars so tests can override them.
// Deploy uploads are capped at 100 MB and drivers.RepoListLimit entries.
var (
	// maxExtractedFileSize is the maximum size of a single extracted file.
	maxExtractedFileSize = int64(datasize.GB)
	// maxExtractedSize allows a 50x compression ratio for the largest uploads.
	maxExtractedSize = int64(5 * datasize.GB)
	// maxEntries is the maximum number of entries in an archive.
	maxEntries = drivers.RepoListLimit
)

func Download(ctx context.Context, downloadURL, downloadDst, projPath string, clean, ignorePaths bool) error {
	// The download URL is signed, so errors leave it out.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL, http.NoBody)
	if err != nil {
		return urlutils.RedactError(err)
	}

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return urlutils.RedactError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to download file: status code %d", resp.StatusCode)
	}

	out, err := os.Create(downloadDst)
	if err != nil {
		return err
	}
	defer os.Remove(downloadDst)

	// Writer the body to file
	_, err = io.Copy(out, resp.Body)
	if err != nil {
		out.Close()
		return err
	}
	out.Close()

	// clean the projPath first to remove any files from previous download
	if clean {
		_ = os.RemoveAll(projPath)
	}

	// untar to the project path
	err = untar(ctx, downloadDst, filepath.Clean(projPath), ignorePaths)
	if err != nil {
		return err
	}
	return nil
}

func CreateAndUpload(ctx context.Context, files []drivers.DirEntry, root, url string, headers map[string]string) error {
	// generate a tar ball
	b := &bytes.Buffer{}

	err := createTar(b, files, root)
	if err != nil {
		return err
	}

	err = uploadTarBall(ctx, url, b, headers)
	if err != nil {
		return err
	}

	return nil
}

func Create(ctx context.Context, files []drivers.DirEntry, root string) (*bytes.Buffer, error) {
	b := &bytes.Buffer{}

	err := createTar(b, files, root)
	if err != nil {
		return nil, err
	}

	return b, nil
}

func Upload(ctx context.Context, url string, body io.Reader, headers map[string]string) error {
	err := uploadTarBall(ctx, url, body, headers)
	if err != nil {
		return err
	}

	return nil
}

// borrowed from https://github.com/goreleaser/goreleaser/blob/main/pkg/archive/tar/tar.go with minor changes
func createTar(writer io.Writer, files []drivers.DirEntry, root string) error {
	gw, err := gzip.NewWriterLevel(writer, gzip.BestCompression)
	if err != nil {
		return err
	}
	defer gw.Close()
	tw := tar.NewWriter(gw)
	defer tw.Close()
	for _, entry := range files {
		if drivers.IsIgnored(entry.Path, ignoreFileList) {
			continue
		}
		fullPath := filepath.Join(root, entry.Path)
		info, err := os.Lstat(fullPath)
		if err != nil {
			return fmt.Errorf("%s: %w", fullPath, err)
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: repo contains symlinks", entry.Path)
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return fmt.Errorf("%s: %w", fullPath, err)
		}
		header.Name = entry.Path
		if err = tw.WriteHeader(header); err != nil {
			return fmt.Errorf("%s: %w", fullPath, err)
		}
		if info.IsDir() {
			continue
		}

		file, err := os.Open(fullPath)
		if err != nil {
			return fmt.Errorf("%s: %w", fullPath, err)
		}
		if _, err := io.Copy(tw, file); err != nil {
			file.Close()
			return fmt.Errorf("%s: %w", fullPath, err)
		}
		file.Close()
	}
	return nil
}

// untar extracts the gzipped tarball at src into dest.
// It rejects links, entries outside dest, and archives over the limits.
// If ignorePaths is true, it skips drivers.IsIgnored entries, including .git.
func untar(ctx context.Context, src, dest string, ignorePaths bool) error {
	file, err := os.Open(src)
	if err != nil {
		return err
	}
	defer file.Close()

	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer gz.Close()
	tarReader := tar.NewReader(gz)
	var entries int
	var totalSize int64
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		header, err := tarReader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				break // End of tar archive
			}
			return err
		}

		entries++
		if entries > maxEntries {
			return fmt.Errorf("archive has more than %d entries", maxEntries)
		}
		if header.Size > maxExtractedFileSize {
			return fmt.Errorf("archive entry %q is larger than %s", header.Name, datasize.ByteSize(maxExtractedFileSize).HR())
		}
		// Count skipped entries too; skipping still decompresses them.
		totalSize += header.Size
		if totalSize > maxExtractedSize {
			return fmt.Errorf("archive is larger than %s when extracted", datasize.ByteSize(maxExtractedSize).HR())
		}

		// Normalize so the ignore check and the target agree; rejects ".." escapes.
		p, err := fileutil.NormalizeRepoPath(header.Name)
		if err != nil {
			return fmt.Errorf("invalid archive entry: %w", err)
		}
		if ignorePaths && drivers.IsIgnored(p, nil) {
			continue
		}
		target := filepath.Join(dest, filepath.FromSlash(p))

		switch header.Typeflag {
		case tar.TypeDir:
			// Handle directory
			if err := os.MkdirAll(target, header.FileInfo().Mode()); err != nil {
				return err
			}
		case tar.TypeReg:
			// Handle regular file
			if err := os.MkdirAll(filepath.Dir(target), os.ModePerm); err != nil {
				return err
			}
			outFile, err := os.Create(target)
			if err != nil {
				return err
			}
			// The tar reader returns exactly header.Size bytes, which was checked above.
			_, err = io.CopyN(outFile, tarReader, header.Size)
			if err != nil {
				outFile.Close()
				return err
			}
			outFile.Close()
		default:
			// Includes symlinks and hard links.
			return fmt.Errorf("unsupported header type: %c", header.Typeflag)
		}
	}
	return nil
}

func uploadTarBall(ctx context.Context, url string, body io.Reader, headers map[string]string) error {
	// Create a put request
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, body)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}

	// Execute the request
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("failed to execute request: %w", urlutils.RedactError(err))
	}
	defer resp.Body.Close()

	// Check the response
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("failed to upload file: status code %d, response %s", resp.StatusCode, string(body))
	}
	return nil
}
