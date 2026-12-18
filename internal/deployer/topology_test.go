package deployer

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type fakeBrainClient struct {
	host, username, password string
	found                    bool
	err                      error
	redeemedRef              string
}

func (f *fakeBrainClient) RedeemRegistryCredential(_ context.Context, ref string) (string, string, string, bool, error) {
	f.redeemedRef = ref
	return f.host, f.username, f.password, f.found, f.err
}

func TestCreateRegistryPullSecretRedeemsRefBeforeBuildingSecret(t *testing.T) {
	ctx := context.Background()
	k8s := fake.NewSimpleClientset()
	brain := &fakeBrainClient{host: "registry.example.com", username: "bot", password: "redeemed-secret", found: true}
	activities := NewActivitiesWithBrainClient(k8s, brain)

	secretName, err := activities.createRegistryPullSecret(ctx, "ns-1", "api", TopologyWorkload{
		Name:     "api",
		Registry: &RegistryAuth{Host: "registry.example.com", Ref: "scan-123"},
	})
	if err != nil {
		t.Fatalf("createRegistryPullSecret returned error: %v", err)
	}
	if brain.redeemedRef != "scan-123" {
		t.Fatalf("expected redemption of scan-123, got %q", brain.redeemedRef)
	}
	secret, err := k8s.CoreV1().Secrets("ns-1").Get(ctx, secretName, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get secret: %v", err)
	}
	if !strings.Contains(string(secret.Data[corev1.DockerConfigJsonKey]), "redeemed-secret") {
		t.Fatalf("secret does not contain the redeemed password")
	}
}

func TestCreateRegistryPullSecretRefNotFound(t *testing.T) {
	a := NewActivitiesWithBrainClient(fake.NewSimpleClientset(), &fakeBrainClient{found: false})
	_, err := a.createRegistryPullSecret(context.Background(), "ns-1", "api", TopologyWorkload{
		Name:     "api",
		Registry: &RegistryAuth{Ref: "gone"},
	})
	if err == nil || !strings.Contains(err.Error(), "not found or expired") {
		t.Fatalf("expected not-found error, got %v", err)
	}
}

func TestCreateRegistryPullSecretRefWithoutBrainClient(t *testing.T) {
	a := NewActivities(fake.NewSimpleClientset())
	_, err := a.createRegistryPullSecret(context.Background(), "ns-1", "api", TopologyWorkload{
		Name:     "api",
		Registry: &RegistryAuth{Ref: "x"},
	})
	if err == nil {
		t.Fatal("expected error when no brain client configured")
	}
}
