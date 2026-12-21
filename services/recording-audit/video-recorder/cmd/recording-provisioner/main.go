package main

import (
	"context"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
)

func main() {
	runtime, err := mtls.Setup(mtls.RecordingProvisioner)
	if err != nil {
		log.Fatalf("recording-provisioner: mTLS identity: %v", err)
	}
	if !runtime.Enabled() {
		log.Fatal("recording-provisioner: mutual TLS is mandatory")
	}
	days, err := strconv.ParseUint(os.Getenv("S3_RETENTION_DAYS"), 10, 16)
	if err != nil || days == 0 || days > 36500 {
		log.Fatal("recording-provisioner: S3_RETENTION_DAYS must be between 1 and 36500")
	}
	store, err := infrastructure.NewS3ObjectStore(os.Getenv("S3_ENDPOINT"), os.Getenv("S3_BUCKET"), os.Getenv("S3_ACCESS_KEY"), os.Getenv("S3_SECRET_KEY"), os.Getenv("S3_CA_FILE"), os.Getenv("S3_TLS_SERVICE"), runtime.Credentials().TrustDomain(), runtime.Credentials(), false)
	if err != nil {
		log.Fatalf("recording-provisioner: S3 client: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.ConfigureDefaultRetention(ctx, uint(days)); err != nil {
		log.Fatalf("recording-provisioner: WORM configuration: %v", err)
	}
	log.Printf("recording-provisioner: verified Object Lock, versioning and %d-day COMPLIANCE default retention", days)
}
