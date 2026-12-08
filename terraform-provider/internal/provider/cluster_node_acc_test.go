package provider

import (
	"context"
	"fmt"
	"net/http/httptest"
	"os"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

// nodeURL is unresolvable on purpose: a real master's config push to it fails
// fast and only marks the node offline.
func nodeURL(name string) string { return fmt.Sprintf("http://%s.invalid:4000", name) }

func clusterNodeConfig(target accTarget, name, url, key string) string {
	return target.providerBlock() + fmt.Sprintf(
		"resource \"elihole_cluster_node\" \"test\" {\n  name    = %q\n  url     = %q\n  api_key = %q\n}\n", name, url, key)
}

// deleteNodeByNameOnCleanup removes leftovers on a real instance if a step failed.
func deleteNodeByNameOnCleanup(t *testing.T, target accTarget, names ...string) {
	t.Cleanup(func() {
		for _, name := range names {
			if n, err := target.client.FindNodeByName(context.Background(), name); err == nil {
				_ = target.client.DeleteNode(context.Background(), n.ID)
			}
		}
	})
}

func checkIDIs(name string, want func() int64) resource.TestCheckFunc {
	return resource.TestCheckResourceAttrWith(name, "id", func(v string) error {
		if v != strconv.FormatInt(want(), 10) {
			return fmt.Errorf("id = %s, want %d", v, want())
		}
		return nil
	})
}

func TestAccClusterNode(t *testing.T) {
	target := newAccTarget(t)
	ctx := context.Background()
	base := "tf-" + acctest.RandString(8)
	renamed := base + "-b"
	deleteNodeByNameOnCleanup(t, target, base, renamed)
	res := "elihole_cluster_node.test"
	var reregisteredID int64

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			if _, err := target.client.FindNodeByName(ctx, renamed); !client.IsNotFound(err) {
				return fmt.Errorf("node %s still registered after destroy (err=%v)", renamed, err)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				Config: clusterNodeConfig(target, base, nodeURL(base), "k1"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "name", base),
					resource.TestCheckResourceAttr(res, "url", nodeURL(base)),
					resource.TestCheckResourceAttr(res, "api_key", "k1"),
					resource.TestCheckResourceAttrSet(res, "id"),
					recordID(res),
				),
			},
			{
				// Rename, new URL and new key: one in-place update, id kept.
				Config: clusterNodeConfig(target, renamed, nodeURL(renamed), "k2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "name", renamed),
					resource.TestCheckResourceAttr(res, "url", nodeURL(renamed)),
					resource.TestCheckResourceAttr(res, "api_key", "k2"),
					checkIDIs(res, func() int64 { return lastIDs[res] }),
				),
			},
			{
				// api_key is write-only: import can't recover it.
				ResourceName:            res,
				ImportState:             true,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"api_key"},
			},
			{
				ResourceName:            res,
				ImportState:             true,
				ImportStateId:           renamed,
				ImportStateVerify:       true,
				ImportStateVerifyIgnore: []string{"api_key"},
			},
			{
				ResourceName:  res,
				ImportState:   true,
				ImportStateId: "no-such-node-" + base,
				ExpectError:   regexp.MustCompile(`no cluster node named`),
			},
			{
				// Deleted in the UI, then the slave re-registered under the same name
				// with another URL: Read follows the name (new id) and the plan is an
				// update back to the configured URL, not a create.
				PreConfig: func() {
					if err := target.client.DeleteNode(ctx, lastIDs[res]); err != nil {
						t.Fatalf("out-of-band delete: %v", err)
					}
					n, err := target.client.CreateNode(ctx, client.NodeInput{Name: renamed, URL: nodeURL(renamed + "-auto"), APIKey: "auto"})
					if err != nil {
						t.Fatalf("simulated re-registration: %v", err)
					}
					reregisteredID = n.ID
				},
				Config: clusterNodeConfig(target, renamed, nodeURL(renamed), "k2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "url", nodeURL(renamed)),
					checkIDIs(res, func() int64 { return reregisteredID }),
					recordID(res),
				),
			},
			{
				// Plain out-of-band delete (nothing re-registered): recreated.
				PreConfig: func() {
					if err := target.client.DeleteNode(ctx, lastIDs[res]); err != nil {
						t.Fatalf("out-of-band delete: %v", err)
					}
				},
				Config: clusterNodeConfig(target, renamed, nodeURL(renamed), "k2"),
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(res, plancheck.ResourceActionCreate),
				}},
			},
		},
	})
}

// A slave that registered itself before the first apply: create fails with a
// hint, import by name adopts it, the next apply sets url/api_key from config.
func TestAccClusterNodeAlreadyRegistered(t *testing.T) {
	target := newAccTarget(t)
	ctx := context.Background()
	name := "tf-" + acctest.RandString(8)
	deleteNodeByNameOnCleanup(t, target, name)
	res := "elihole_cluster_node.test"
	cfg := clusterNodeConfig(target, name, nodeURL(name), "managed-key")

	if _, err := target.client.CreateNode(ctx, client.NodeInput{Name: name, URL: nodeURL(name + "-self"), APIKey: "self-key"}); err != nil {
		t.Fatalf("simulated self-registration: %v", err)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config:      cfg,
				ExpectError: regexp.MustCompile(`(?s)already registered.*tofu import\s+<resource address>\s+` + name),
			},
			{
				Config:             cfg,
				ResourceName:       res,
				ImportState:        true,
				ImportStateId:      name,
				ImportStatePersist: true,
			},
			{
				Config: cfg,
				ConfigPlanChecks: resource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{
					plancheck.ExpectResourceAction(res, plancheck.ResourceActionUpdate),
				}},
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(res, "url", nodeURL(name)),
					resource.TestCheckResourceAttr(res, "api_key", "managed-key"),
				),
			},
			{
				Config:   cfg,
				PlanOnly: true,
			},
		},
	})
}

func TestAccClusterNodeValidation(t *testing.T) {
	target := newAccTarget(t)
	cases := map[string]struct{ name, url, key, err string }{
		"blank name":     {"  ", "http://n.invalid", "k", `Blank value`},
		"empty name":     {"", "http://n.invalid", "k", `string length must be at least 1`},
		"not http":       {"n", "ftp://n.invalid", "k", `Invalid node URL`},
		"url whitespace": {"n", "http://n.invalid\\n", "k", `must not contain whitespace`},
		"blank api_key":  {"n", "http://n.invalid", " ", `Blank value`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config: target.providerBlock() + fmt.Sprintf(
						"resource \"elihole_cluster_node\" \"x\" {\n  name = %q\n  url = \"%s\"\n  api_key = %q\n}\n", tc.name, tc.url, tc.key),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

// Fake only: a slave refuses node management with 409.
func TestAccClusterNodeOnSlave(t *testing.T) {
	if os.Getenv("ELIHOLE_ENDPOINT") != "" {
		t.Skip("needs a slave; covered by the ExUnit API tests")
	}
	f := newFake("fake-key")
	f.role = "slave"
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	target := accTarget{endpoint: srv.URL, key: "fake-key"}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      clusterNodeConfig(target, "n", "http://n.invalid", "k"),
			ExpectError: regexp.MustCompile(`HTTP 409: this node is a cluster slave`),
		}},
	})
}
