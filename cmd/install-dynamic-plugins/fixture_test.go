package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/tarball"
	"github.com/stretchr/testify/require"

	"github.com/redhat-developer/rhdh-operator/pkg/fetcher"
)

// ociFixture is a local, in-memory OCI registry serving plugin images and
// catalog index images. It lets the CLI be exercised end to end without
// Kubernetes, TypeScript or a network.
type ociFixture struct {
	t       *testing.T
	server  *httptest.Server
	baseURL string
}

func newOCIFixture(t *testing.T) *ociFixture {
	t.Helper()
	reg := registry.New()
	server := httptest.NewServer(reg)
	t.Cleanup(server.Close)
	return &ociFixture{t: t, server: server, baseURL: strings.TrimPrefix(server.URL, "http://")}
}

// pushImage pushes an image with a single tar layer built from the given
// files (path -> content) and the given manifest annotations.
func (f *ociFixture) pushImage(ref string, files map[string]string, annotations map[string]string) {
	f.t.Helper()

	var tarBuf bytes.Buffer
	tw := tar.NewWriter(&tarBuf)
	for path, content := range files {
		require.NoError(f.t, tw.WriteHeader(&tar.Header{
			Name: path,
			Mode: 0644,
			Size: int64(len(content)),
		}))
		_, err := tw.Write([]byte(content))
		require.NoError(f.t, err)
	}
	require.NoError(f.t, tw.Close())

	layer, err := tarball.LayerFromOpener(func() (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(tarBuf.Bytes())), nil
	})
	require.NoError(f.t, err)

	img, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{
		Architecture: "amd64",
		OS:           "linux",
		RootFS:       v1.RootFS{Type: "layers"},
	})
	require.NoError(f.t, err)
	img, err = mutate.AppendLayers(img, layer)
	require.NoError(f.t, err)
	annotated, ok := mutate.Annotations(img, annotations).(v1.Image)
	require.True(f.t, ok)
	img = annotated

	parsed, err := name.ParseReference(ref, name.Insecure)
	require.NoError(f.t, err)
	require.NoError(f.t, remote.Write(parsed, img, remote.WithTransport(f.server.Client().Transport)))
}

// pushPluginImage pushes a valid dynamic plugin artifact: the
// io.backstage.dynamic-packages annotation and a layer containing the plugin
// subdirectory named after the image.
func (f *ociFixture) pushPluginImage(repoTag, pluginDir string, files map[string]string) {
	f.t.Helper()
	layerFiles := make(map[string]string, len(files))
	for path, content := range files {
		layerFiles[pluginDir+"/"+path] = content
	}
	f.pushImage(repoTag, layerFiles, map[string]string{fetcher.PluginAnnotation: pluginDir})
}

func pluginPackageJSON(name string) string {
	return fmt.Sprintf(`{"name":"%s","version":"1.0.0"}`, name)
}

// writeFileDir creates dir and writes name/content pairs relative to it.
func writeFileDir(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0755))
		require.NoError(t, os.WriteFile(path, []byte(content), 0644))
	}
}
