package extractor

import "testing"

func extractTerraform(t *testing.T, path, content string) ([]Ref, []SkippedRef) {
	t.Helper()
	_, refs, skipped, err := NewTerraform().Extract(NewFile(path, []byte(content)))
	if err != nil {
		t.Fatalf("Extract: %v", err)
	}
	return refs, skipped
}

func TestIsTerraform(t *testing.T) {
	for path, want := range map[string]bool{
		"provider.tf":         true,
		"main.TF":             true,
		"main.tf.json":        false,
		"main.yaml":           false,
		"Chart.yaml":          false,
		".terraform.lock.hcl": false,
	} {
		if got := IsTerraform(path); got != want {
			t.Errorf("IsTerraform(%q) = %v, want %v", path, got, want)
		}
	}
}

func TestTerraformTypeAndMatch(t *testing.T) {
	ex := NewTerraform()
	if ex.Type() != "terraform" {
		t.Errorf("Type = %q, want terraform", ex.Type())
	}
	if !ex.Match(NewFile("provider.tf", nil)) {
		t.Error("Match should accept a .tf file")
	}
	if ex.Match(NewFile("values.yaml", nil)) {
		t.Error("Match should reject a non-.tf file")
	}
}

func TestTerraformExtractSingleProvider(t *testing.T) {
	refs, skipped := extractTerraform(t, "provider.tf", `
terraform {
  required_version = ">= 1.5.0"

  required_providers {
    truenas = {
      source  = "deevus/truenas"
      version = "~> 0.16"
    }
  }
}
`)
	if len(skipped) != 0 {
		t.Errorf("unexpected skips: %+v", skipped)
	}
	if len(refs) != 1 {
		t.Fatalf("refs = %d, want 1", len(refs))
	}
	want := Ref{Name: "deevus/truenas", Chart: "truenas", Protocol: ProtocolTerraform, Repository: "deevus/truenas", CurrentVersion: "~> 0.16"}
	if refs[0] != want {
		t.Errorf("ref = %+v, want %+v", refs[0], want)
	}
}

func TestTerraformExtractMultipleProviders(t *testing.T) {
	refs, skipped := extractTerraform(t, "provider.tf", `
terraform {
  required_providers {
    cloudflare = {
      source  = "cloudflare/cloudflare"
      version = "~> 4.0"
    }
    vault = {
      source  = "hashicorp/vault"
      version = "~> 4.0"
    }
    random = {
      source  = "hashicorp/random"
      version = "~> 3.0"
    }
  }
}
`)
	if len(skipped) != 0 {
		t.Errorf("unexpected skips: %+v", skipped)
	}
	if len(refs) != 3 {
		t.Fatalf("refs = %d, want 3", len(refs))
	}
	if refs[0].Name != "cloudflare/cloudflare" || refs[1].Name != "hashicorp/vault" || refs[2].Name != "hashicorp/random" {
		t.Errorf("unexpected sources: %q %q %q", refs[0].Name, refs[1].Name, refs[2].Name)
	}
}

func TestTerraformIgnoresKeywordInComments(t *testing.T) {
	refs, _ := extractTerraform(t, "provider.tf", `
# required_providers {
#   fake = {
#     source  = "example/fake"
#     version = "~> 1.0"
#   }
# }
terraform {
  required_providers { // a trailing comment
    real = {
      source  = "hashicorp/real"
      version = "~> 2.0"
    }
  }
}
`)
	if len(refs) != 1 || refs[0].Name != "hashicorp/real" {
		t.Errorf("refs = %+v, want only hashicorp/real", refs)
	}
}

func TestTerraformExtractIsOrderIndependent(t *testing.T) {
	refs, _ := extractTerraform(t, "provider.tf", `
required_providers {
  bpg = {
    version = "~> 0.106"
    source  = "bpg/proxmox"
  }
}
`)
	if len(refs) != 1 || refs[0].Name != "bpg/proxmox" || refs[0].CurrentVersion != "~> 0.106" {
		t.Errorf("refs = %+v, want bpg/proxmox ~> 0.106", refs)
	}
}

func TestTerraformSkipsProviderWithoutVersion(t *testing.T) {
	refs, skipped := extractTerraform(t, "provider.tf", `
required_providers {
  loose = {
    source = "hashicorp/loose"
  }
}
`)
	if len(refs) != 0 {
		t.Errorf("refs = %+v, want none", refs)
	}
	if len(skipped) != 1 || skipped[0].Name != "hashicorp/loose" || skipped[0].Reason != "provider has no version constraint" {
		t.Errorf("skipped = %+v, want one no-version skip", skipped)
	}
}

func TestTerraformSkipsProviderWithoutSource(t *testing.T) {
	refs, skipped := extractTerraform(t, "provider.tf", `
required_providers {
  orphan = {
    version = "~> 1.0"
  }
}
`)
	if len(refs) != 0 {
		t.Errorf("refs = %+v, want none", refs)
	}
	if len(skipped) != 1 || skipped[0].Name != "orphan" || skipped[0].Reason != "provider has no source" {
		t.Errorf("skipped = %+v, want one no-source skip", skipped)
	}
}

func TestTerraformHandlesMultipleBlocksAndStrayText(t *testing.T) {
	refs, _ := extractTerraform(t, "provider.tf", `
required_providers {
  first = {
    source  = "hashicorp/first"
    version = "~> 1.0"
  }
}

resource "null_resource" "x" {
  triggers = { value = "not a provider" }
}

required_providers {
  second = {
    source  = "hashicorp/second"
    version = "~> 2.0"
  }
}
`)
	if len(refs) != 2 || refs[0].Name != "hashicorp/first" || refs[1].Name != "hashicorp/second" {
		t.Errorf("refs = %+v, want first then second", refs)
	}
}

func TestTerraformIgnoresBlockCommentsAndHeredocs(t *testing.T) {
	block := "required_providers {\n fake = {source = \"example/fake\", version = \"1\"}\n}\n"
	refs, _ := extractTerraform(t, "main.tf", "/*\n"+block+"*/\nlocals {\n example = <<TEXT\n"+block+"TEXT\n}\nrequired_providers {\n real = { /* placeholder */ source = \"example/real\", version = \"1\" }\n}\n")
	if len(refs) != 1 || refs[0].Name != "example/real" {
		t.Fatalf("got %+v", refs)
	}
}
