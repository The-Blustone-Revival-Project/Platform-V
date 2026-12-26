// SPDX-License-Identifier: GPL-3.0-only
package httpapi

import "testing"

func TestRegistryConfigAllowsEmptyDirectoryWithoutWeakeningStaticConfig(t *testing.T) {
	c := Config{AppCode: "_SR"}
	if c.ValidateRegistry() == nil {
		t.Fatal("missing adapter identity accepted")
	}
	c.TransportIdentities = []string{"spiffe://test/adapter"}
	if c.ValidateRegistry() != nil {
		t.Fatal("empty registry directory must start in maintenance")
	}
	if c.Validate() == nil {
		t.Fatal("static routing still requires servers")
	}
	c.AppCode = ""
	if c.ValidateRegistry() == nil {
		t.Fatal("app code is required")
	}
	c.AppCode = "_SR"
	c.Servers = []Server{{ID: 1, PublicURL: "not-a-url"}}
	if c.ValidateRegistry() == nil {
		t.Fatal("invalid supplied row accepted")
	}
}
