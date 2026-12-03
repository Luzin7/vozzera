package r2

import (
	"context"
	"io"
	"net/http"
	"time"

	"github.com/Luzin7/vozzera-backend/internal/shared/storage"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type Config struct {
	AccountID       string
	AccessKeyID     string
	SecretAccessKey string
	Bucket          string
}

type Client struct {
	bucket string
	client *s3.Client
	signer *s3.PresignClient
}

func NewClient(cfg Config) *Client {
	client := s3.New(s3.Options{
		Region:       "auto",
		UsePathStyle: true,
		BaseEndpoint: aws.String("https://" + cfg.AccountID + ".r2.cloudflarestorage.com"),
		Credentials:  credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		HTTPClient:   &http.Client{Timeout: 5 * time.Second},
	})
	return &Client{bucket: cfg.Bucket, client: client, signer: s3.NewPresignClient(client)}
}

func (c *Client) Put(ctx context.Context, key, contentType string, body io.Reader, size int64) error {
	_, err := c.client.PutObject(ctx, &s3.PutObjectInput{Bucket: &c.bucket, Key: &key, ContentType: &contentType, ContentLength: &size, Body: body})
	return err
}

func (c *Client) Delete(ctx context.Context, key string) error {
	_, err := c.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &c.bucket, Key: &key})
	return err
}

func (c *Client) List(ctx context.Context, prefix string) ([]storage.ObjectInfo, error) {
	paginator := s3.NewListObjectsV2Paginator(c.client, &s3.ListObjectsV2Input{Bucket: &c.bucket, Prefix: &prefix})
	objects := []storage.ObjectInfo{}
	for paginator.HasMorePages() {
		page, err := paginator.NextPage(ctx)
		if err != nil {
			return nil, err
		}
		for _, object := range page.Contents {
			if object.Key == nil || object.LastModified == nil {
				continue
			}
			objects = append(objects, storage.ObjectInfo{Key: *object.Key, Size: aws.ToInt64(object.Size), LastModified: *object.LastModified})
		}
	}
	return objects, nil
}

func (c *Client) PresignGet(ctx context.Context, key string, ttl time.Duration) (storage.SignedURL, error) {
	signed, err := c.signer.PresignGetObject(ctx, &s3.GetObjectInput{Bucket: &c.bucket, Key: &key}, s3.WithPresignExpires(ttl))
	if err != nil {
		return storage.SignedURL{}, err
	}
	return storage.SignedURL{URL: signed.URL, ExpiresAt: time.Now().Add(ttl)}, nil
}

func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, string, error) {
	result, err := c.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &c.bucket, Key: &key})
	if err != nil {
		return nil, "", err
	}
	return result.Body, aws.ToString(result.ContentType), nil
}
