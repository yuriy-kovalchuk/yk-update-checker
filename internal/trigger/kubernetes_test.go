package trigger

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/fake"
	typedbatchv1 "k8s.io/client-go/kubernetes/typed/batch/v1"
)

func newTestKubernetes(objs ...runtime.Object) *Kubernetes {
	return NewKubernetes(fake.NewClientset(objs...), "ns", "scanner")
}

func testCronJob() *batchv1.CronJob {
	return &batchv1.CronJob{
		ObjectMeta: metav1.ObjectMeta{Name: "scanner", Namespace: "ns"},
	}
}

func manualJob(name string, conditions ...batchv1.JobCondition) *batchv1.Job {
	return &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: "ns",
			Labels:    map[string]string{"update-checker/trigger": "manual"},
		},
		Status: batchv1.JobStatus{Conditions: conditions},
	}
}

func TestTriggerCreatesJob(t *testing.T) {
	kt := newTestKubernetes(testCronJob())

	name, err := kt.createJob(context.Background())
	if err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	if !strings.HasPrefix(name, "scanner-manual-") {
		t.Errorf("job name %q, want prefix scanner-manual-", name)
	}

	job, err := kt.client.BatchV1().Jobs("ns").Get(context.Background(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatalf("get created job: %v", err)
	}
	if job.Labels["update-checker/trigger"] != "manual" {
		t.Errorf("missing manual trigger label: %v", job.Labels)
	}
	if job.Spec.TTLSecondsAfterFinished == nil || *job.Spec.TTLSecondsAfterFinished != manualJobTTLSeconds {
		t.Errorf("TTLSecondsAfterFinished = %v, want %d", job.Spec.TTLSecondsAfterFinished, manualJobTTLSeconds)
	}
}

func TestTriggerRefusedWhileScheduledJobActive(t *testing.T) {
	cj := testCronJob()
	cj.Status.Active = []corev1.ObjectReference{{Name: "scanner-29200000"}}
	kt := newTestKubernetes(cj)

	if _, err := kt.createJob(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("err = %v, want ErrAlreadyRunning", err)
	}
}

func TestTriggerRefusedWhileManualJobActive(t *testing.T) {
	kt := newTestKubernetes(testCronJob(), manualJob("scanner-manual-1"))

	if _, err := kt.createJob(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("err = %v, want ErrAlreadyRunning", err)
	}
}

func TestTriggerAllowedAfterManualJobFinished(t *testing.T) {
	done := manualJob("scanner-manual-1", batchv1.JobCondition{
		Type: batchv1.JobComplete, Status: corev1.ConditionTrue,
	})
	kt := newTestKubernetes(testCronJob(), done)

	if _, err := kt.createJob(context.Background()); err != nil {
		t.Fatalf("Trigger after finished job: %v", err)
	}
}

func TestSecondTriggerRefused(t *testing.T) {
	kt := newTestKubernetes(testCronJob())

	if _, err := kt.createJob(context.Background()); err != nil {
		t.Fatalf("first Trigger: %v", err)
	}
	if _, err := kt.createJob(context.Background()); !errors.Is(err, ErrAlreadyRunning) {
		t.Fatalf("second Trigger err = %v, want ErrAlreadyRunning", err)
	}
}

func TestRunning(t *testing.T) {
	kt := newTestKubernetes(testCronJob())
	if kt.Running(context.Background()) {
		t.Error("Running = true with no jobs")
	}

	if _, err := kt.createJob(context.Background()); err != nil {
		t.Fatalf("Trigger: %v", err)
	}
	if !kt.Running(context.Background()) {
		t.Error("Running = false while manual job active")
	}

	failed := manualJob("scanner-manual-old", batchv1.JobCondition{
		Type: batchv1.JobFailed, Status: corev1.ConditionTrue,
	})
	kt2 := newTestKubernetes(testCronJob(), failed)
	if kt2.Running(context.Background()) {
		t.Error("Running = true with only finished jobs")
	}
}

func TestManualJobNameFitsTheLabelLimit(t *testing.T) {
	now := time.Unix(1761319999, 0)
	if got := manualJobName("yk-update-checker-scanner", now); got != "yk-update-checker-scanner-manual-1761319999" {
		t.Errorf("short name changed: %q", got)
	}
	long := strings.Repeat("a", 43) + "-b-scanner" // 52, the CronJob maximum
	got := manualJobName(long, now)
	if len(got) > 63 || strings.Contains(got, "--") {
		t.Errorf("manualJobName(%d chars) = %q (%d chars), want <= 63 and no empty segment", len(long), got, len(got))
	}
}

func TestUnavailableWithoutCronJob(t *testing.T) {
	if !newTestKubernetes(testCronJob()).Available() {
		t.Error("unavailable with the CronJob present")
	}
	if newTestKubernetes().Available() {
		t.Error("available with no CronJob to create Jobs from")
	}
}

// blockingClient serves only BatchV1: the first CronJob Get blocks until released, later ones signal arrival; Fake.Invokes' one lock would serialise every call.
type blockingClient struct {
	kubernetes.Interface
	entered chan struct{} // the first Get has arrived and is blocked
	release chan struct{} // closing it lets every Get return
	arrived chan struct{} // buffered: a Get beyond the first has arrived

	mu   sync.Mutex
	gets int
}

func (c *blockingClient) BatchV1() typedbatchv1.BatchV1Interface { return blockingBatch{c: c} }

type blockingBatch struct {
	typedbatchv1.BatchV1Interface
	c *blockingClient
}

func (b blockingBatch) CronJobs(string) typedbatchv1.CronJobInterface {
	return blockingCronJobs{c: b.c}
}
func (b blockingBatch) Jobs(string) typedbatchv1.JobInterface { return blockingJobs{c: b.c} }

type blockingCronJobs struct {
	typedbatchv1.CronJobInterface
	c *blockingClient
}

func (j blockingCronJobs) Get(ctx context.Context, _ string, _ metav1.GetOptions) (*batchv1.CronJob, error) {
	j.c.mu.Lock()
	j.c.gets++
	first := j.c.gets == 1
	j.c.mu.Unlock()
	if first {
		j.c.entered <- struct{}{}
	} else {
		select {
		case j.c.arrived <- struct{}{}:
		default:
		}
	}
	if !first {
		return testCronJob(), nil
	}
	select {
	case <-j.c.release:
		return testCronJob(), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type blockingJobs struct {
	typedbatchv1.JobInterface
	c *blockingClient
}

func (j blockingJobs) List(context.Context, metav1.ListOptions) (*batchv1.JobList, error) {
	return &batchv1.JobList{}, nil
}

// TestRunningDoesNotHoldTheLockWhileFetching: a slow API server must not block a concurrent Trigger — the mutex guards only the cached answer.
func TestRunningDoesNotHoldTheLockWhileFetching(t *testing.T) {
	c := &blockingClient{entered: make(chan struct{}), release: make(chan struct{}), arrived: make(chan struct{}, 1)}
	kt := &Kubernetes{client: c, namespace: "ns", cronJob: "scanner", available: true}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); kt.Running(context.Background()) }()
	<-c.entered
	go func() { defer wg.Done(); kt.Running(context.Background()) }()
	select {
	case <-c.arrived:
	case <-time.After(2 * time.Second):
		close(c.release)
		wg.Wait()
		t.Fatal("the second Running never reached the API: the mutex is held across the fetch")
	}
	close(c.release)
	wg.Wait()
}

// TestRunningIsCached (B10): dashboard polls must not each cost a Get and a List against the API server.
func TestRunningIsCached(t *testing.T) {
	kt := newTestKubernetes(testCronJob())
	client := kt.client.(*fake.Clientset)
	client.ClearActions() // ignore the startup check
	for range 5 {
		kt.Running(context.Background())
	}
	if n := len(client.Actions()); n != 2 { // one Get cronjob + one List jobs
		t.Errorf("5 Running calls made %d API calls, want 2 (one uncached answer)", n)
	}
	// A trigger is news: the next poll must say "scanning" without waiting out the cache.
	if _, err := kt.createJob(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !kt.Running(context.Background()) {
		t.Error("Running = false right after a trigger")
	}
}
