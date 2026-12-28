package report

import (
	"context"
	"testing"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"

	"github.com/yuriy-kovalchuk/yk-update-checker/internal/scan"
)

func TestKubeBackendRoundTrip(t *testing.T) {
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		repoScans: "RepositoryScanList", dependencies: "DependencyList",
	})
	ctx := context.Background()
	k := Kube{Client: client, Namespace: "ns"}
	w := Writer{Backend: k, History: 3}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", ""), res("b", "2.0", "", "")}}); err != nil {
		t.Fatal(err)
	}
	if err := w.Repo(ctx, scan.RepoScan{Repo: "homelab", Results: []scan.Result{res("a", "1.0", "1.1", "")}}); err != nil {
		t.Fatal(err)
	}
	deps, err := k.ListDependencies(ctx, "homelab")
	if err != nil || len(deps) != 1 || deps[0].Status.Dependency != "a" || deps[0].Status.OutdatedSince == nil {
		t.Fatalf("dependencies = %+v, %v; want only a, outdated", deps, err)
	}
	repos, err := k.ListRepositoryScans(ctx)
	if err != nil || len(repos) != 1 || len(repos[0].Status.History) != 2 {
		t.Fatalf("repository scans = %+v, %v; want one with 2 runs", repos, err)
	}
}

func TestForeignDependencySurvivesWriteAndPrune(t *testing.T) {
	ctx := context.Background()
	client := dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{repoScans: "RepositoryScanList", dependencies: "DependencyList"})
	for _, b := range []Backend{Files{Dir: t.TempDir()}, Kube{Client: client, Namespace: "ns"}} {
		w := Writer{Backend: b, Instance: "one"}
		r := res("a", "1", "2", "")
		s := scan.RepoScan{Repo: r.Source, Results: []scan.Result{r}}
		d := Dependency{}
		d.Name = DependencyName(r)
		d.Labels = map[string]string{LabelRepoID: RepoID(r.Source), LabelInstance: "two"}
		if err := b.PutDependency(ctx, &d); err != nil {
			t.Fatal(err)
		}
		if err := w.Repo(ctx, s); err == nil {
			t.Errorf("%T accepted foreign dependency", b)
		}
		if err := w.Repo(ctx, scan.RepoScan{Repo: r.Source}); err != nil {
			t.Fatal(err)
		}
		if err := w.Prune(ctx, nil); err != nil {
			t.Fatal(err)
		}
		list, err := b.ListDependencies(ctx, "")
		if err != nil || len(list) != 1 || list[0].Labels[LabelInstance] != "two" {
			t.Errorf("%T lost foreign dependency", b)
		}
	}
}

func TestKubeRechecksLabelsBeforeReplacing(t *testing.T) {
	ctx := t.Context()
	client := dynamicfake.NewSimpleDynamicClient(runtime.NewScheme())
	k := Kube{Client: client, Namespace: "ns"}
	var d Dependency
	d.Name = "example"
	d.Labels = map[string]string{LabelInstance: "original", LabelAcknowledged: "true"}
	if err := k.PutDependency(ctx, &d); err != nil {
		t.Fatal(err)
	}
	d.Labels = map[string]string{LabelInstance: "other"}
	if err := k.PutDependency(ctx, &d); err == nil {
		t.Fatal("overwrote a different release")
	}
	d.Labels = map[string]string{LabelInstance: "original"}
	if err := k.PutDependency(ctx, &d); err != nil {
		t.Fatal(err)
	}
	got, err := client.Resource(dependencies).Namespace("ns").Get(ctx, d.Name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if got.GetLabels()[LabelAcknowledged] != "true" {
		t.Fatal("lost the live acknowledgement")
	}
}
