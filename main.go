package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/tkjftkjf/mine-easy/internal/adminsecret"
	"github.com/tkjftkjf/mine-easy/internal/httpapi"
	"github.com/tkjftkjf/mine-easy/internal/servers"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

var webHandler http.Handler = http.NotFoundHandler()

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	namespace := os.Getenv("NAMESPACE")
	if namespace == "" {
		return errors.New("NAMESPACE is required")
	}
	secretName, secretKey := os.Getenv("ADMIN_SECRET_NAME"), os.Getenv("ADMIN_SECRET_KEY")
	if secretName == "" || secretKey == "" {
		return errors.New("ADMIN_SECRET_NAME and ADMIN_SECRET_KEY are required")
	}
	config, err := rest.InClusterConfig()
	if err != nil {
		return fmt.Errorf("load in-cluster Kubernetes config: %w", err)
	}
	config.Timeout = 10 * time.Second
	client, err := kubernetes.NewForConfig(config)
	if err != nil {
		return fmt.Errorf("create Kubernetes client: %w", err)
	}
	hash, err := adminsecret.Ensure(ctx, client, namespace, secretName, secretKey, os.Stdout)
	if err != nil {
		return err
	}
	manager := servers.New(client, namespace)

	mux := http.NewServeMux()
	api := httpapi.New(manager, hash)
	mux.Handle("/api/", api)
	mux.Handle("/api", api)
	mux.Handle("/healthz", api)
	mux.Handle("/", webHandler)
	server := &http.Server{
		Addr: ":8080", Handler: mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Minute,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	reconcileCtx, cancel := context.WithCancel(ctx)
	reconciled := make(chan struct{})
	go func() {
		defer close(reconciled)
		reconcile(reconcileCtx, manager)
	}()
	defer func() {
		cancel()
		<-reconciled
	}()

	served := make(chan error, 1)
	go func() { served <- server.ListenAndServe() }()
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			_ = server.Close()
			return fmt.Errorf("shut down HTTP server: %w", err)
		}
		return nil
	}
}

func reconcile(ctx context.Context, manager *servers.Manager) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		if err := manager.Reconcile(ctx); err != nil && ctx.Err() == nil {
			log.Printf("reconcile servers: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
