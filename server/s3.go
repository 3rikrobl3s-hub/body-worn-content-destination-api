package server

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// Uploader copies a completed local container to a remote object store.
type Uploader interface {
	Upload(ctx context.Context, key string, body io.Reader, size int64) error
	HealthCheck(ctx context.Context) error
}

// S3Config is persisted in settings.cfg. Credentials are never stored here;
// they come from the environment / default AWS credential chain.
type S3Config struct {
	Bucket   string `json:"Bucket"`
	Region   string `json:"Region,omitempty"`
	Prefix   string `json:"Prefix,omitempty"`
	Endpoint string `json:"Endpoint,omitempty"`
}

type S3Uploader struct {
	client   *s3.Client
	uploader *manager.Uploader
	bucket   string
}

func NewS3Uploader(cfg *S3Config) (*S3Uploader, error) {
	if cfg == nil || strings.TrimSpace(cfg.Bucket) == "" {
		return nil, fmt.Errorf("s3 bucket is required")
	}
	optFns := []func(*config.LoadOptions) error{}
	if cfg.Region != "" {
		optFns = append(optFns, config.WithRegion(cfg.Region))
	}
	awsCfg, err := config.LoadDefaultConfig(context.Background(), optFns...)
	if err != nil {
		return nil, fmt.Errorf("load aws config: %w", err)
	}
	client := s3.NewFromConfig(awsCfg, func(o *s3.Options) {
		if cfg.Endpoint != "" {
			o.BaseEndpoint = aws.String(cfg.Endpoint)
			o.UsePathStyle = true
		}
	})
	return &S3Uploader{
		client:   client,
		uploader: manager.NewUploader(client),
		bucket:   cfg.Bucket,
	}, nil
}

func (u *S3Uploader) Upload(ctx context.Context, key string, body io.Reader, size int64) error {
	_, err := u.uploader.Upload(ctx, &s3.PutObjectInput{
		Bucket: aws.String(u.bucket),
		Key:    aws.String(key),
		Body:   body,
	})
	return err
}

func (u *S3Uploader) HealthCheck(ctx context.Context) error {
	_, err := u.client.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String(u.bucket)})
	return err
}

// localIngestUploader records completion without copying bytes off-box.
type localIngestUploader struct{}

func (localIngestUploader) Upload(context.Context, string, io.Reader, int64) error {
	return nil
}

func (localIngestUploader) HealthCheck(context.Context) error {
	return nil
}

func s3ObjectKey(prefix, container, object string) string {
	parts := make([]string, 0, 3)
	if p := strings.Trim(prefix, "/"); p != "" {
		parts = append(parts, p)
	}
	parts = append(parts, container, object)
	return strings.Join(parts, "/")
}
