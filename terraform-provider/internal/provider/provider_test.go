package provider

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-framework/providerserver"
	"github.com/hashicorp/terraform-plugin-go/tfprotov6"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

var testProviderFactories = map[string]func() (tfprotov6.ProviderServer, error){
	"elihole": providerserver.NewProtocol6WithError(New("test")()),
}

// TestMain defaults the acceptance harness to OpenTofu when it is on PATH.
func TestMain(m *testing.M) {
	if os.Getenv("TF_ACC_TERRAFORM_PATH") == "" {
		if tofu, err := exec.LookPath("tofu"); err == nil {
			_ = os.Setenv("TF_ACC_TERRAFORM_PATH", tofu)
			if os.Getenv("TF_ACC_PROVIDER_HOST") == "" {
				_ = os.Setenv("TF_ACC_PROVIDER_HOST", "registry.opentofu.org")
			}
		}
	}
	os.Exit(m.Run())
}

// accTarget is the API the acceptance tests run against: a real instance when
// ELIHOLE_ENDPOINT/ELIHOLE_API_KEY are set, otherwise an in-process fake.
type accTarget struct {
	endpoint, key string
	client        *client.Client
}

func newAccTarget(t *testing.T) accTarget {
	t.Helper()
	endpoint, key := os.Getenv("ELIHOLE_ENDPOINT"), os.Getenv("ELIHOLE_API_KEY")
	if endpoint == "" {
		key = "fake-key"
		srv := newFakeAPI(key)
		t.Cleanup(srv.Close)
		endpoint = srv.URL
	}
	return accTarget{endpoint: endpoint, key: key, client: client.New(endpoint, key, 10*time.Second)}
}

func (a accTarget) providerBlock() string {
	return fmt.Sprintf("provider \"elihole\" {\n  endpoint = %q\n  api_key  = %q\n}\n", a.endpoint, a.key)
}

func TestProviderSchemaValid(t *testing.T) {
	p := New("test")()
	ctx := context.Background()
	srv, err := providerserver.NewProtocol6WithError(p)()
	if err != nil {
		t.Fatal(err)
	}
	schemaResp, err := srv.GetProviderSchema(ctx, &tfprotov6.GetProviderSchemaRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range schemaResp.Diagnostics {
		t.Errorf("schema diagnostic: %s: %s", d.Summary, d.Detail)
	}
	for _, name := range []string{"elihole_adlist", "elihole_blocked_domain", "elihole_allowed_domain", "elihole_local_dns_record", "elihole_settings", "elihole_cluster_node"} {
		if _, ok := schemaResp.ResourceSchemas[name]; !ok {
			t.Errorf("missing resource %s", name)
		}
	}
}
