package provider

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

func TestAccAdlist(t *testing.T) {
	target := newAccTarget(t)
	suffix := acctest.RandString(8)
	addr := fmt.Sprintf("https://lists.example.com/tf-%s.txt", suffix)

	cfg := func(extra string) string {
		return target.providerBlock() + fmt.Sprintf(`
resource "elihole_adlist" "test" {
  address = %q
  %s
}
`, addr, extra)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(`comment = "first"`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("elihole_adlist.test", "address", addr),
					resource.TestCheckResourceAttr("elihole_adlist.test", "enabled", "true"),
					resource.TestCheckResourceAttr("elihole_adlist.test", "comment", "first"),
					resource.TestCheckResourceAttr("elihole_adlist.test", "domain_count", "0"),
					resource.TestCheckResourceAttrSet("elihole_adlist.test", "id"),
				),
			},
			{
				// Update in place: disable and drop the comment.
				Config: cfg(`enabled = false`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr("elihole_adlist.test", "enabled", "false"),
					resource.TestCheckNoResourceAttr("elihole_adlist.test", "comment"),
					recordID("elihole_adlist.test"),
				),
			},
			{
				ResourceName:      "elihole_adlist.test",
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      "elihole_adlist.test",
				ImportState:       true,
				ImportStateId:     addr,
				ImportStateVerify: true,
			},
			{
				// Out-of-band delete is detected and recreated.
				PreConfig:          deleteOutOfBand(t, target, "elihole_adlist.test", ""),
				Config:             cfg(`enabled = false`),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccBlockedDomain(t *testing.T) {
	testAccDomainEntry(t, "elihole_blocked_domain", client.Blocklist)
}
func TestAccAllowedDomain(t *testing.T) {
	testAccDomainEntry(t, "elihole_allowed_domain", client.Whitelist)
}

func testAccDomainEntry(t *testing.T, resType, list string) {
	target := newAccTarget(t)
	domain := fmt.Sprintf("tf-%s.example.com", acctest.RandString(8))
	name := resType + ".test"

	cfg := func(body string) string {
		return target.providerBlock() + fmt.Sprintf("resource %q \"test\" {\n%s\n}\n", resType, body)
	}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg(fmt.Sprintf(`domain = %q`, domain)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "domain", domain),
					resource.TestCheckResourceAttr(name, "type", "exact"),
					resource.TestCheckResourceAttr(name, "enabled", "true"),
					resource.TestCheckResourceAttr(name, "source", "terraform"),
					resource.TestCheckNoResourceAttr(name, "comment"),
				),
			},
			{
				// Domain/type change is an in-place update (id is kept).
				Config: cfg(fmt.Sprintf("domain  = %q\ntype    = \"wildcard\"\nenabled = false\ncomment = \"managed\"", "*."+domain)),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "domain", "*."+domain),
					resource.TestCheckResourceAttr(name, "type", "wildcard"),
					resource.TestCheckResourceAttr(name, "enabled", "false"),
					resource.TestCheckResourceAttr(name, "comment", "managed"),
					resource.TestCheckResourceAttr(name, "source", "terraform"),
					recordID(name),
				),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateVerify: true,
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     "wildcard:*." + domain,
				ImportStateVerify: true,
			},
			{
				PreConfig:          deleteOutOfBand(t, target, name, list),
				Config:             cfg(fmt.Sprintf("domain  = %q\ntype    = \"wildcard\"\nenabled = false\ncomment = \"managed\"", "*."+domain)),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

// Regex patterns keep their case on the server (\D must not become \d), so an
// uppercase pattern passes validation and applies with an empty follow-up plan.
func TestAccRegexEntryKeepsCase(t *testing.T) {
	target := newAccTarget(t)
	pattern := fmt.Sprintf(`^TF-%s\D+\.example\.com$`, acctest.RandString(8))
	name := "elihole_blocked_domain.re"
	cfg := target.providerBlock() + fmt.Sprintf("resource \"elihole_blocked_domain\" \"re\" {\n  domain = %q\n  type   = \"regex\"\n}\n", pattern)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg,
				Check:  resource.TestCheckResourceAttr(name, "domain", pattern),
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     "regex:" + pattern,
				ImportStateVerify: true,
			},
		},
	})
}

func TestAccDomainEntryValidation(t *testing.T) {
	target := newAccTarget(t)
	cases := map[string]struct{ body, err string }{
		"uppercase":            {`domain = "Ads.Example.com"`, `Domain is not normalized`},
		"whitespace":           {`domain = " ads.example.com"`, `Domain is not normalized`},
		"regex whitespace":     {"domain = \" ^ads\\\\D\"\ntype = \"regex\"", `Domain is not normalized`},
		"uppercase w/ exact":   {"domain = \"Ads.com\"\ntype = \"exact\"", `Domain is not normalized`},
		"uppercase, type null": {"domain = \"Ads.com\"\ntype = null", `Domain is not normalized`},
		"wildcard w/o prefix":  {"domain = \"example.com\"\ntype = \"wildcard\"", `Invalid wildcard domain`},
		"bad type":             {"domain = \"example.com\"\ntype = \"glob\"", `value must be one of`},
		"empty comment":        {"domain = \"example.com\"\ncomment = \"\"", `string length must be at least 1`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config:      target.providerBlock() + "resource \"elihole_blocked_domain\" \"x\" {\n" + tc.body + "\n}\n",
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

func TestAccAdlistValidation(t *testing.T) {
	target := newAccTarget(t)
	for name, addr := range map[string]string{
		"not http":         "ftp://example.com/list",
		"trailing newline": "https://example.com/list\\n",
	} {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config:      target.providerBlock() + fmt.Sprintf("resource \"elihole_adlist\" \"x\" {\n  address = \"%s\"\n}\n", addr),
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(`Invalid adlist address`),
				}},
			})
		})
	}
}

func TestAccDuplicateEntrySurfacesServerError(t *testing.T) {
	target := newAccTarget(t)
	domain := fmt.Sprintf("dup-%s.example.com", acctest.RandString(8))
	cfg := target.providerBlock() + fmt.Sprintf(`
resource "elihole_blocked_domain" "a" { domain = %q }
resource "elihole_blocked_domain" "b" {
  domain     = %q
  depends_on = [elihole_blocked_domain.a]
}
`, domain, domain)
	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config:      cfg,
			ExpectError: regexp.MustCompile(`has already been taken`),
		}},
	})
}

// deleteOutOfBand removes the resource behind Terraform's back (list "" = adlist).
func deleteOutOfBand(t *testing.T, target accTarget, name, list string) func() {
	return func() {
		// State is not reachable from PreConfig: use the id captured by recordID.
		id, ok := lastIDs[name]
		if !ok {
			t.Fatalf("no id recorded for %s", name)
		}
		var err error
		if list == "" {
			err = target.client.DeleteAdlist(context.Background(), id)
		} else {
			err = target.client.DeleteEntry(context.Background(), list, id)
		}
		if err != nil {
			t.Fatalf("out-of-band delete of %s: %v", name, err)
		}
	}
}

// lastIDs records resource ids seen by recordID checks (tests run sequentially per resource name).
var lastIDs = map[string]int64{}

func recordID(name string) resource.TestCheckFunc {
	return func(s *terraform.State) error {
		rs, ok := s.RootModule().Resources[name]
		if !ok {
			return fmt.Errorf("%s not in state", name)
		}
		id, err := strconv.ParseInt(rs.Primary.ID, 10, 64)
		if err != nil {
			return err
		}
		lastIDs[name] = id
		return nil
	}
}
