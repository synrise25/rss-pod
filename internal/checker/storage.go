package checker

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/minio/minio-go/v7"

	"github.com/synrise25/rss-pod/internal/config"
	"github.com/synrise25/rss-pod/internal/httpclient"
	"github.com/synrise25/rss-pod/internal/storage"
)

func checkMinIO(ctx context.Context, cfg *config.Config) (string, error) {
	client, err := storage.NewMinIOClient(cfg.Runtime.Storage)
	if err != nil {
		return "", err
	}
	store := cfg.Runtime.Storage
	buckets := []string{store.PrivateBucket, store.MediaBucket}
	for _, bucket := range buckets {
		exists, err := client.BucketExists(ctx, bucket)
		if err != nil {
			return "", fmt.Errorf("access bucket %s: %w", bucket, err)
		}
		if !exists {
			return "", fmt.Errorf("bucket %s does not exist", bucket)
		}
		name := "healthchecks/" + uuid.NewString() + ".txt"
		payload := []byte("ok")
		if _, err := client.PutObject(ctx, bucket, name, bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
			return "", fmt.Errorf("write bucket %s: %w", bucket, err)
		}
		if err := client.RemoveObject(ctx, bucket, name, minio.RemoveObjectOptions{}); err != nil {
			return "", fmt.Errorf("remove healthcheck object from %s: %w", bucket, err)
		}
	}
	return strings.Join(buckets, ", ") + " read/write OK", nil
}

func checkPublicMedia(ctx context.Context, cfg *config.Config) (string, error) {
	store := cfg.Runtime.Storage
	client, err := storage.NewMinIOClient(store)
	if err != nil {
		return "", err
	}
	name := "healthchecks/" + uuid.NewString() + ".txt"
	payload := []byte("rss-pod public media check")
	if _, err := client.PutObject(ctx, store.MediaBucket, name, bytes.NewReader(payload), int64(len(payload)), minio.PutObjectOptions{ContentType: "text/plain"}); err != nil {
		return "", fmt.Errorf("write public media test object: %w", err)
	}
	remove := func() error {
		return client.RemoveObject(ctx, store.MediaBucket, name, minio.RemoveObjectOptions{})
	}

	publicURL := strings.TrimRight(store.PublicMediaBaseURL, "/") + "/" + name
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, publicURL, nil)
	if err != nil {
		_ = remove()
		return "", err
	}
	resp, err := httpclient.Direct(20 * time.Second).Do(req)
	if err != nil {
		_ = remove()
		return "", fmt.Errorf("read public media URL: %w", err)
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 1024))
	expiration := resp.Header.Get("X-Amz-Expiration")
	resp.Body.Close()
	removeErr := remove()
	if removeErr != nil {
		return "", fmt.Errorf("remove public media test object: %w", removeErr)
	}
	if readErr != nil {
		return "", fmt.Errorf("read public media response: %w", readErr)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("public media URL returned HTTP %d", resp.StatusCode)
	}
	if !bytes.Equal(body, payload) {
		return "", fmt.Errorf("public media response did not match uploaded object")
	}
	if expiration != "" {
		return "anonymous read OK; lifecycle " + expiration, nil
	}
	return "anonymous read OK", nil
}
