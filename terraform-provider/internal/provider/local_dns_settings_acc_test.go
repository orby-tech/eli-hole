package provider

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"testing"

	"github.com/hashicorp/terraform-plugin-testing/helper/acctest"
	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"

	"github.com/orby-tech/eli-hole/terraform-provider/internal/client"
)

func TestAccLocalDNSRecord(t *testing.T) {
	target := newAccTarget(t)
	domain := fmt.Sprintf("tf-%s.lan", acctest.RandString(8))
	name := "elihole_local_dns_record.test"

	cfg := func(body string) string {
		return target.providerBlock() + fmt.Sprintf("resource \"elihole_local_dns_record\" \"test\" {\n  domain = %q\n%s\n}\n", domain, body)
	}
	v6 := "target  = \"fd00::10\"\ntype    = \"AAAA\"\nenabled = false"

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{
			{
				Config: cfg("target  = \"192.168.1.10\"\ncomment = \"nas\""),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "domain", domain),
					resource.TestCheckResourceAttr(name, "type", "A"),
					resource.TestCheckResourceAttr(name, "target", "192.168.1.10"),
					resource.TestCheckResourceAttr(name, "enabled", "true"),
					resource.TestCheckResourceAttr(name, "comment", "nas"),
					resource.TestCheckResourceAttrSet(name, "id"),
				),
			},
			{
				// Type/target change is an in-place update (id is kept); comment cleared.
				Config: cfg(v6),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "type", "AAAA"),
					resource.TestCheckResourceAttr(name, "target", "fd00::10"),
					resource.TestCheckResourceAttr(name, "enabled", "false"),
					resource.TestCheckNoResourceAttr(name, "comment"),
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
				ImportStateId:     "AAAA:" + domain,
				ImportStateVerify: true,
			},
			{
				ResourceName:  name,
				ImportState:   true,
				ImportStateId: "MX:" + domain,
				ExpectError:   regexp.MustCompile(`Invalid import id`),
			},
			{
				PreConfig: func() {
					if err := target.client.DeleteLocalRecord(context.Background(), lastIDs[name]); err != nil {
						t.Fatalf("out-of-band delete: %v", err)
					}
				},
				Config:             cfg(v6),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccLocalDNSRecordValidation(t *testing.T) {
	target := newAccTarget(t)
	cases := map[string]struct{ body, err string }{
		"uppercase domain":   {"domain = \"NAS.lan\"\ntarget = \"10.0.0.1\"", `Domain is not normalized`},
		"padded domain":      {"domain = \" nas.lan\"\ntarget = \"10.0.0.1\"", `Domain is not normalized`},
		"A with IPv6":        {"domain = \"nas.lan\"\ntarget = \"fd00::1\"", `type A needs an IPv4`},
		"AAAA with IPv4":     {"domain = \"nas.lan\"\ntype = \"AAAA\"\ntarget = \"10.0.0.1\"", `type AAAA needs an IPv6`},
		"CNAME with spaces":  {"domain = \"nas.lan\"\ntype = \"CNAME\"\ntarget = \"a b\"", `type CNAME needs a host`},
		"type null, IPv6":    {"domain = \"nas.lan\"\ntype = null\ntarget = \"fd00::1\"", `type A needs an IPv4`},
		"bad type":           {"domain = \"nas.lan\"\ntype = \"MX\"\ntarget = \"10.0.0.1\"", `value must be one of`},
		"empty comment":      {"domain = \"nas.lan\"\ntarget = \"10.0.0.1\"\ncomment = \"\"", `string length must be at least 1`},
		"lowercase type":     {"domain = \"nas.lan\"\ntype = \"a\"\ntarget = \"10.0.0.1\"", `value must be one of`},
		"IPv4 leading zeros": {"domain = \"nas.lan\"\ntarget = \"010.0.0.1\"", `type A needs an IPv4`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config:      target.providerBlock() + "resource \"elihole_local_dns_record\" \"x\" {\n" + tc.body + "\n}\n",
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}

func TestAccSettings(t *testing.T) {
	target := newAccTarget(t)
	ctx := context.Background()
	name := "elihole_settings.this"

	// Against a real instance this resource rewrites live settings: put them back.
	orig, err := target.client.GetSettings(ctx)
	if err != nil {
		t.Fatalf("read settings: %v", err)
	}
	t.Cleanup(func() {
		ttl := orig.CacheTTL
		if _, err := target.client.UpdateSettings(ctx, client.SettingsInput{Upstreams: orig.Upstreams, CacheTTL: &ttl}); err != nil {
			t.Errorf("restore settings: %v", err)
		}
	})

	cfg := func(body string) string {
		return target.providerBlock() + "resource \"elihole_settings\" \"this\" {\n" + body + "\n}\n"
	}
	final := []string{"[2606:4700:4700::1111]:53", "1.1.1.1:53"}

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		CheckDestroy: func(*terraform.State) error {
			// Destroy only forgets the singleton: the server keeps the last applied list.
			s, err := target.client.GetSettings(ctx)
			if err != nil {
				return err
			}
			if !slices.Equal(s.Upstreams, final) {
				return fmt.Errorf("destroy changed upstreams: %v", s.Upstreams)
			}
			return nil
		},
		Steps: []resource.TestStep{
			{
				// Adopt: only the TTL is managed, upstreams are read back.
				Config: cfg(`cache_ttl = 120`),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "id", "settings"),
					resource.TestCheckResourceAttr(name, "cache_ttl", "120"),
					resource.TestCheckResourceAttrSet(name, "upstreams.0"),
				),
			},
			{
				Config: cfg("upstreams = [\"1.1.1.1:53\", \"[2606:4700:4700::1111]:53\"]\ncache_ttl = 0"),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "upstreams.#", "2"),
					resource.TestCheckResourceAttr(name, "upstreams.0", "1.1.1.1:53"),
					resource.TestCheckResourceAttr(name, "upstreams.1", "[2606:4700:4700::1111]:53"),
					resource.TestCheckResourceAttr(name, "cache_ttl", "0"),
				),
			},
			{
				// Order is significant (priority).
				Config: cfg(fmt.Sprintf("upstreams = [%q, %q]\ncache_ttl = 0", final[0], final[1])),
				Check: resource.ComposeAggregateTestCheckFunc(
					resource.TestCheckResourceAttr(name, "upstreams.0", final[0]),
					resource.TestCheckResourceAttr(name, "upstreams.1", final[1]),
				),
			},
			{
				// Dropping an attribute from config keeps the server value: no diff.
				Config:   cfg(`cache_ttl = 0`),
				PlanOnly: true,
			},
			{
				ResourceName:      name,
				ImportState:       true,
				ImportStateId:     "settings",
				ImportStateVerify: true,
			},
			{
				ResourceName:  name,
				ImportState:   true,
				ImportStateId: "1",
				ExpectError:   regexp.MustCompile(`singleton`),
			},
			{
				// Out-of-band TTL change is drift.
				PreConfig: func() {
					ttl := int64(999)
					if _, err := target.client.UpdateSettings(ctx, client.SettingsInput{CacheTTL: &ttl}); err != nil {
						t.Fatalf("out-of-band update: %v", err)
					}
				},
				Config:             cfg(fmt.Sprintf("upstreams = [%q, %q]\ncache_ttl = 0", final[0], final[1])),
				PlanOnly:           true,
				ExpectNonEmptyPlan: true,
			},
		},
	})
}

func TestAccSettingsValidation(t *testing.T) {
	target := newAccTarget(t)
	cases := map[string]struct{ body, err string }{
		"missing port":       {`upstreams = ["1.1.1.1"]`, `include the port: use "1.1.1.1:53"`},
		"bare IPv6":          {`upstreams = ["2606:4700:4700::1111"]`, `use "\[2606:4700:4700::1111\]:53"`},
		"non-canonical IPv6": {`upstreams = ["[2606:4700:4700:0::1111]:53"]`, `not in canonical form`},
		"uppercase IPv6":     {`upstreams = ["[FD00::1]:53"]`, `not in canonical form`},
		"port zero":          {`upstreams = ["1.1.1.1:0"]`, `port must be 1-65535`},
		"hostname":           {`upstreams = ["dns.google:53"]`, `must be ip:port`},
		"ipv4-compatible":    {`upstreams = ["[::1.2.3.4]:53"]`, `IPv4-compatible`},
		"empty list":         {`upstreams = []`, `at least 1`},
		"duplicates":         {`upstreams = ["1.1.1.1:53", "1.1.1.1:53"]`, `Duplicate List Value`},
		"negative ttl":       {`cache_ttl = -1`, `at least 0`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			resource.Test(t, resource.TestCase{
				ProtoV6ProviderFactories: testProviderFactories,
				Steps: []resource.TestStep{{
					Config:      target.providerBlock() + "resource \"elihole_settings\" \"x\" {\n" + tc.body + "\n}\n",
					PlanOnly:    true,
					ExpectError: regexp.MustCompile(tc.err),
				}},
			})
		})
	}
}
