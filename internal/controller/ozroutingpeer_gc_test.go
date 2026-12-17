package controller

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/go-logr/logr"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	openzrov1 "github.com/openzro/openzro-operator/api/v1"
	"github.com/openzro/openzro-operator/internal/util"
	openzro "github.com/openzro/openzro/management/client/rest"
	"github.com/openzro/openzro/management/server/http/api"
)

func TestStalePeers(t *testing.T) {
	now := time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC)
	group := "grp"
	inGrp := []api.GroupMinimum{{Id: group}}
	live := map[string]struct{}{"peer-us-prod-abc-live": {}}

	peer := func(id, host string, lastSeen time.Time, connected bool, groups []api.GroupMinimum) api.Peer {
		return api.Peer{Id: id, Hostname: host, LastSeen: lastSeen, Connected: connected, Groups: groups}
	}

	peers := []api.Peer{
		peer("live", "peer-us-prod-abc-live", now.Add(-time.Hour), true, inGrp),
		peer("gone-old", "peer-us-prod-abc-gone", now.Add(-time.Hour), false, inGrp),
		peer("gone-zombie", "peer-us-prod-abc-zomb", now.Add(-72*time.Hour), true, inGrp),
		peer("gone-recent", "peer-us-prod-abc-new", now.Add(-time.Minute), false, inGrp),
		peer("other-prefix", "peer-us-prodx-abc", now.Add(-time.Hour), false, inGrp),
		peer("vm-in-group", "openzro-routing-peer-br-1", now.Add(-time.Hour), false, inGrp),
		peer("other-group", "peer-us-prod-abc-other", now.Add(-time.Hour), false, []api.GroupMinimum{{Id: "x"}}),
		peer("never-seen", "peer-us-prod-abc-zero", time.Time{}, false, inGrp),
	}

	got := stalePeers(peers, group, "peer-us-prod-", live, now, 10*time.Minute)

	ids := make([]string, 0, len(got))
	for _, p := range got {
		ids = append(ids, p.Id)
	}
	want := []string{"gone-old", "gone-zombie"}
	if !slices.Equal(ids, want) {
		t.Fatalf("stalePeers() = %v, want %v", ids, want)
	}
}

var _ = Describe("OZRoutingPeer stale peer cleanup", func() {
	const namespace = "default"
	ctx := context.Background()

	var (
		mux        *http.ServeMux
		server     *httptest.Server
		reconciler *OZRoutingPeerReconciler
		mu         sync.Mutex
		deleted    []string
		livePod    *corev1.Pod
	)

	ozrp := &openzrov1.OZRoutingPeer{ObjectMeta: metav1.ObjectMeta{Name: "gc-peer", Namespace: namespace}}
	group := openzrov1.OZGroup{Status: openzrov1.OZGroupStatus{GroupID: util.Ptr("grp")}}

	BeforeEach(func() {
		mux = &http.ServeMux{}
		server = httptest.NewServer(mux)
		reconciler = &OZRoutingPeerReconciler{Client: k8sClient, OpenZro: openzro.New(server.URL, "ABC")}
		deleted = nil

		livePod = &corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{
				Name:      "gc-peer-abc-live",
				Namespace: namespace,
				Labels:    map[string]string{LabelAppKubernetesName: LabelValueRouter},
			},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "c", Image: "i"}}},
		}
		Expect(k8sClient.Create(ctx, livePod)).To(Succeed())

		old := time.Now().Add(-time.Hour)
		mux.HandleFunc("GET /api/peers", func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode([]api.Peer{
				{Id: "live", Hostname: "gc-peer-abc-live", LastSeen: old, Connected: true, Groups: []api.GroupMinimum{{Id: "grp"}}},
				{Id: "stale", Hostname: "gc-peer-abc-gone", LastSeen: old, Connected: true, Groups: []api.GroupMinimum{{Id: "grp"}}},
				{Id: "vm", Hostname: "routing-vm-1", LastSeen: old, Groups: []api.GroupMinimum{{Id: "grp"}}},
			})
		})
		mux.HandleFunc("DELETE /api/peers/{id}", func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			deleted = append(deleted, r.PathValue("id"))
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		})
	})

	AfterEach(func() {
		Expect(k8sClient.Delete(ctx, livePod)).To(Succeed())
		server.Close()
	})

	It("deletes only the peers whose pod is gone", func() {
		Expect(reconciler.handleStalePeers(ctx, ozrp, group, logr.Discard())).To(Succeed())
		Expect(deleted).To(Equal([]string{"stale"}))
	})

	It("does nothing while the group has no ID yet", func() {
		Expect(reconciler.handleStalePeers(ctx, ozrp, openzrov1.OZGroup{}, logr.Discard())).To(Succeed())
		Expect(deleted).To(BeEmpty())
	})
})
