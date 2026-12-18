// Package adminsecret loads the admin password hash from a Kubernetes Secret,
// creating the Secret with a generated password on first start.
package adminsecret

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
)

// Ensure returns the bcrypt hash stored under key in Secret name. If the Secret
// is missing, it generates a password, stores only its hash, and writes the
// password to out once. A concurrent creator's hash is reused without output.
func Ensure(ctx context.Context, client kubernetes.Interface, namespace, name, key string, out io.Writer) (string, error) {
	secrets := client.CoreV1().Secrets(namespace)
	secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
	if err == nil {
		return validHash(secret, name, key)
	}
	if !apierrors.IsNotFound(err) {
		return "", fmt.Errorf("read admin Secret %s: %w", name, err)
	}

	password, err := generatePassword()
	if err != nil {
		return "", err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash admin password: %w", err)
	}
	created := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
		Type:       corev1.SecretTypeOpaque,
		Data:       map[string][]byte{key: hash},
	}
	_, err = secrets.Create(ctx, created, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		secret, err := secrets.Get(ctx, name, metav1.GetOptions{})
		if err != nil {
			return "", fmt.Errorf("read admin Secret %s after race: %w", name, err)
		}
		return validHash(secret, name, key)
	}
	if err != nil {
		return "", fmt.Errorf("create admin Secret %s: %w", name, err)
	}
	if _, err := fmt.Fprintf(out, "initial admin password: %s (stored as a bcrypt hash in Secret %s; delete the Secret and restart the pod to reset)\n", password, name); err != nil {
		return "", fmt.Errorf("print initial admin password: %w", err)
	}
	return string(hash), nil
}

func validHash(secret *corev1.Secret, name, key string) (string, error) {
	hash := string(secret.Data[key])
	if _, err := bcrypt.Cost([]byte(hash)); err != nil || len(hash) != 60 {
		return "", fmt.Errorf("admin Secret %s key %s must contain a bcrypt hash", name, key)
	}
	return hash, nil
}

func generatePassword() (string, error) {
	buf := make([]byte, 18) // 18 random bytes encode to exactly 24 base64url characters.
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate admin password: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}
