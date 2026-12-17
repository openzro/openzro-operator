package controller

import (
	"context"
	"strings"
	"time"

	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	openzrov1 "github.com/openzro/openzro-operator/api/v1"
	"github.com/openzro/openzro/management/server/http/api"
)

// stalePeerGracePeriod is how long a routing peer whose pod no longer
// exists must have been silent before the operator deletes it. It
// covers the window between a pod being replaced and its old peer
// going quiet, and keeps a freshly-listed pod from racing the peer
// list.
const stalePeerGracePeriod = 10 * time.Minute

// handleStalePeers deletes the openZro peers left behind by routing
// peer pods that no longer exist.
//
// Routing peers register with a non-ephemeral setup key (see
// OZRoutingPeerSpec.Ephemeral), so every pod restart leaves a peer
// entry that the management never removes. Those entries stay in the
// routing group, are advertised to every client as routers, and the
// management can keep them marked as connected long after the pod is
// gone. Clients then waste connection attempts on them, and in the
// worst case pick a dead router.
//
// A peer is deleted only when all of these hold:
//   - it is in this OZRoutingPeer's group;
//   - its hostname starts with "<OZRoutingPeer name>-", i.e. it was a
//     pod of this Deployment (VMs or other peers sharing the group are
//     never touched);
//   - no pod with that name exists in the namespace;
//   - it was last seen more than stalePeerGracePeriod ago.
//
// The connected flag is deliberately ignored: the pod being gone is
// authoritative, and stale entries are exactly the ones the management
// fails to mark as disconnected.
//
// Errors are logged and returned; the caller treats them as non-fatal
// so a failing cleanup never blocks the routing peer itself.
func (r *OZRoutingPeerReconciler) handleStalePeers(ctx context.Context, ozrp *openzrov1.OZRoutingPeer, nbGroup openzrov1.OZGroup, logger logr.Logger) error {
	if nbGroup.Status.GroupID == nil {
		return nil
	}

	reader := r.APIReader
	if reader == nil {
		reader = r.Client
	}

	// Uncached, namespace- and label-scoped read: the operator does not
	// otherwise watch pods, and a cache would mean a cluster-wide pod
	// informer just for this.
	pods := corev1.PodList{}
	err := reader.List(ctx, &pods,
		client.InNamespace(ozrp.Namespace),
		client.MatchingLabels{LabelAppKubernetesName: LabelValueRouter},
	)
	if err != nil {
		logger.Error(errKubernetesAPI, "error listing routing peer pods", "err", err)
		return err
	}

	livePods := make(map[string]struct{}, len(pods.Items))
	for _, pod := range pods.Items {
		livePods[pod.Name] = struct{}{}
	}

	peers, err := r.OpenZro.Peers.List(ctx)
	if err != nil {
		logger.Error(erropenZroAPI, "error listing peers", "err", err)
		return err
	}

	for _, peer := range stalePeers(peers, *nbGroup.Status.GroupID, ozrp.Name+"-", livePods, time.Now(), stalePeerGracePeriod) {
		logger.Info("Deleting stale routing peer", "peer-id", peer.Id, "hostname", peer.Hostname, "last-seen", peer.LastSeen)
		err = r.OpenZro.Peers.Delete(ctx, peer.Id)
		if err != nil && !strings.Contains(err.Error(), "not found") {
			logger.Error(erropenZroAPI, "error deleting stale peer", "peer-id", peer.Id, "err", err)
			return err
		}
	}

	return nil
}

// stalePeers returns the peers of groupID that belonged to a pod named
// "<hostnamePrefix>..." which is no longer in livePods and that have
// been silent for longer than grace.
func stalePeers(peers []api.Peer, groupID, hostnamePrefix string, livePods map[string]struct{}, now time.Time, grace time.Duration) []api.Peer {
	var stale []api.Peer
	for _, peer := range peers {
		if !strings.HasPrefix(peer.Hostname, hostnamePrefix) {
			continue
		}
		if _, alive := livePods[peer.Hostname]; alive {
			continue
		}
		if peer.LastSeen.IsZero() || now.Sub(peer.LastSeen) < grace {
			continue
		}
		if !inGroup(peer, groupID) {
			continue
		}
		stale = append(stale, peer)
	}
	return stale
}

func inGroup(peer api.Peer, groupID string) bool {
	for _, g := range peer.Groups {
		if g.Id == groupID {
			return true
		}
	}
	return false
}
