package storage

import (
	"context"
	"io"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type ObjectConfig struct {
	Endpoint  string
	AccessKey string
	SecretKey string
	Bucket    string
	Region    string
	UseSSL    bool
}

type Objects struct {
	client *minio.Client
	bucket string
}

func NewObjects(ctx context.Context, config ObjectConfig) (*Objects, error) {
	client, err := minio.New(config.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(config.AccessKey, config.SecretKey, ""),
		Secure: config.UseSSL,
		Region: config.Region,
	})
	if err != nil {
		return nil, err
	}
	exists, err := client.BucketExists(ctx, config.Bucket)
	if err != nil {
		return nil, err
	}
	if !exists {
		if err := client.MakeBucket(ctx, config.Bucket, minio.MakeBucketOptions{Region: config.Region}); err != nil {
			return nil, err
		}
	}
	return &Objects{client: client, bucket: config.Bucket}, nil
}

func (objects *Objects) Put(ctx context.Context, key string, body io.Reader, size int64, contentType string) error {
	_, err := objects.client.PutObject(ctx, objects.bucket, key, body, size, minio.PutObjectOptions{
		ContentType: contentType,
	})
	return err
}

func (objects *Objects) Get(ctx context.Context, key string) (*minio.Object, error) {
	object, err := objects.client.GetObject(ctx, objects.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	if _, err := object.Stat(); err != nil {
		object.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return object, nil
}

func (objects *Objects) Delete(ctx context.Context, key string) error {
	return objects.client.RemoveObject(ctx, objects.bucket, key, minio.RemoveObjectOptions{})
}
