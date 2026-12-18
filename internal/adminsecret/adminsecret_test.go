package adminsecret

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"golang.org/x/crypto/bcrypt"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"
)

const (
	testNamespace = "minecraft"
	testName      = "mine-easy-admin"
	testKey       = "password-hash"
	prefix        = "initial admin password: "
)

func testSecret(t *testing.T, hash []byte) *corev1.Secret {
	t.Helper()
	return &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: testName, Namespace: testNamespace},
		Data:       map[string][]byte{testKey: hash},
	}
}

func storedHash(t *testing.T) []byte {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte("existing"), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	return hash
}

func TestEnsureCreatesMissingSecret(t *testing.T) {
	client := fake.NewSimpleClientset()
	var out bytes.Buffer

	hash, err := Ensure(context.Background(), client, testNamespace, testName, testKey, &out)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}

	line := out.String()
	if strings.Count(line, prefix) != 1 || !strings.HasSuffix(line, "\n") {
		t.Fatalf("want exactly one password line, got %q", line)
	}
	password := strings.Fields(strings.TrimPrefix(line, prefix))[0]
	if len(password) != 24 {
		t.Fatalf("password length = %d, want 24", len(password))
	}
	if err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)); err != nil {
		t.Fatalf("returned hash does not match printed password: %v", err)
	}

	stored, err := client.CoreV1().Secrets(testNamespace).Get(context.Background(), testName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get created Secret: %v", err)
	}
	if len(stored.Data) != 1 || string(stored.Data[testKey]) != hash {
		t.Fatalf("Secret data = %v, want only the hash under %s", stored.Data, testKey)
	}
}

func TestEnsureReusesExistingHash(t *testing.T) {
	hash := storedHash(t)
	client := fake.NewSimpleClientset(testSecret(t, hash))
	var out bytes.Buffer

	got, err := Ensure(context.Background(), client, testNamespace, testName, testKey, &out)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got != string(hash) {
		t.Fatalf("hash = %q, want stored hash", got)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output %q", out.String())
	}
	for _, a := range client.Actions() {
		if a.GetVerb() == "create" {
			t.Fatalf("unexpected create action %v", a)
		}
	}
}

func TestEnsureAlreadyExistsRaceUsesStoredHash(t *testing.T) {
	hash := storedHash(t)
	client := fake.NewSimpleClientset()
	// Another replica creates the Secret between our Get and Create.
	client.PrependReactor("create", "secrets", func(action k8stesting.Action) (bool, runtime.Object, error) {
		if err := client.Tracker().Add(testSecret(t, hash)); err != nil {
			t.Fatal(err)
		}
		return true, nil, apierrors.NewAlreadyExists(schema.GroupResource{Resource: "secrets"}, testName)
	})
	var out bytes.Buffer

	got, err := Ensure(context.Background(), client, testNamespace, testName, testKey, &out)
	if err != nil {
		t.Fatalf("Ensure: %v", err)
	}
	if got != string(hash) {
		t.Fatalf("hash = %q, want the concurrently stored hash", got)
	}
	if out.Len() != 0 {
		t.Fatalf("password must not be printed on the race path, got %q", out.String())
	}
}

func TestEnsureRejectsInvalidHash(t *testing.T) {
	client := fake.NewSimpleClientset(testSecret(t, []byte("not-a-bcrypt-hash")))
	var out bytes.Buffer

	_, err := Ensure(context.Background(), client, testNamespace, testName, testKey, &out)
	if err == nil || !strings.Contains(err.Error(), "must contain a bcrypt hash") {
		t.Fatalf("err = %v, want invalid hash error", err)
	}
	if out.Len() != 0 {
		t.Fatalf("unexpected output %q", out.String())
	}
}
