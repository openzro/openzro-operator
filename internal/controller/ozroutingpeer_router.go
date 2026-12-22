package controller

import (
	"context"
	"fmt"
	"strings"

	"github.com/go-logr/logr"
	openzrov1 "github.com/openzro/openzro-operator/api/v1"
	"github.com/openzro/openzro/management/server/http/api"
)

// Several OZRoutingPeers can resolve to the same openZro Network (every
// peer in a cluster without --namespaced-networks, every peer in a
// namespace with it). Each peer therefore owns exactly one router in that
// network, the one routing through its own OZGroup, and never touches the
// routers of the others. See openzro-operator#53.

const routerMetric = 9999

// isNotFoundErr reports whether a management API error means the object is gone.
func isNotFoundErr(err error) bool {
	return err != nil && strings.Contains(err.Error(), "not found")
}

// routesOnlyGroup reports whether the router's peer groups are exactly groupID.
func routesOnlyGroup(router api.NetworkRouter, groupID string) bool {
	return groupID != "" && router.PeerGroups != nil &&
		len(*router.PeerGroups) == 1 && (*router.PeerGroups)[0] == groupID
}

// isOwnRouter reports whether router belongs to the routing peer whose
// status holds routerID and whose OZGroup has groupID.
func isOwnRouter(router api.NetworkRouter, routerID *string, groupID string) bool {
	if routerID != nil && router.Id == *routerID {
		return true
	}
	return routesOnlyGroup(router, groupID)
}

// findOwnRouter returns the router recorded in routerID. When that one is
// missing, it falls back to a router that routes only through groupID, which
// recovers a router whose ID was lost from the status. It never returns a
// router serving another peer's group.
func findOwnRouter(routers []api.NetworkRouter, routerID *string, groupID string) *api.NetworkRouter {
	if routerID != nil {
		for i := range routers {
			if routers[i].Id == *routerID {
				return &routers[i]
			}
		}
	}
	for i := range routers {
		if routesOnlyGroup(routers[i], groupID) {
			return &routers[i]
		}
	}
	return nil
}

// splitRouters separates the routers owned by this routing peer from the
// routers of other peers sharing the network.
func splitRouters(routers []api.NetworkRouter, routerID *string, groupID string) (own, others []api.NetworkRouter) {
	for _, router := range routers {
		if isOwnRouter(router, routerID, groupID) {
			own = append(own, router)
		} else {
			others = append(others, router)
		}
	}
	return own, others
}

// routerUpToDate reports whether router has the settings the operator manages.
func routerUpToDate(router api.NetworkRouter, groupID string) bool {
	return router.Enabled && router.Masquerade && router.Metric == routerMetric &&
		routesOnlyGroup(router, groupID)
}

// desiredRouter is the router request for a routing peer whose OZGroup has groupID.
func desiredRouter(groupID string) api.NetworkRouterRequest {
	return api.NetworkRouterRequest{
		Enabled:    true,
		Masquerade: true,
		Metric:     routerMetric,
		PeerGroups: &[]string{groupID},
	}
}

// deleteRouters deletes the given routers from the network, ignoring ones already gone.
func (r *OZRoutingPeerReconciler) deleteRouters(
	ctx context.Context, networkID string, routers []api.NetworkRouter, logger logr.Logger,
) error {
	for _, router := range routers {
		logger.Info("Deleting openZro Network Router", "network", networkID, "id", router.Id)
		err := r.OpenZro.Networks.Routers(networkID).Delete(ctx, router.Id)
		if err != nil && !isNotFoundErr(err) {
			logger.Error(erropenZroAPI, "error deleting network router", "err", err)
			return fmt.Errorf("deleting network router %s: %w", router.Id, err)
		}
	}
	return nil
}

// deleteNetworkOZResources deletes the OZResources that point at networkID
// and returns how many still exist (they leave once their finalizers ran).
func (r *OZRoutingPeerReconciler) deleteNetworkOZResources(
	ctx context.Context, networkID string, logger logr.Logger,
) (int, error) {
	nbResourceList := openzrov1.OZResourceList{}
	if err := r.Client.List(ctx, &nbResourceList); err != nil {
		logger.Error(errKubernetesAPI, "error listing OZResource", "err", err)
		return 0, fmt.Errorf("listing OZResources: %w", err)
	}

	remaining := 0
	for i := range nbResourceList.Items {
		ozrs := &nbResourceList.Items[i]
		if ozrs.Spec.NetworkID != networkID {
			continue
		}
		remaining++
		if ozrs.DeletionTimestamp != nil {
			continue
		}
		logger.Info("Deleting OZResource", "namespace", ozrs.Namespace, "name", ozrs.Name)
		if err := r.Client.Delete(ctx, ozrs); err != nil {
			logger.Error(errKubernetesAPI, "error deleting OZResource", "err", err)
			return 0, fmt.Errorf("deleting OZResource %s/%s: %w", ozrs.Namespace, ozrs.Name, err)
		}
	}
	return remaining, nil
}

// cleanupNetwork removes what a deleted routing peer owns in its network.
// It always removes the peer's own router. The OZResources pointing at the
// network and the network itself go only when no other peer routes it,
// and the network only once the management API holds no resources in it.
// Once done it clears Status.NetworkID and Status.RouterID; while
// OZResources are still being finalized it leaves them set, and the
// caller requeues.
func (r *OZRoutingPeerReconciler) cleanupNetwork(
	ctx context.Context, ozrp *openzrov1.OZRoutingPeer, groupID string, logger logr.Logger,
) error {
	networkID := *ozrp.Status.NetworkID
	done := func() error {
		ozrp.Status.NetworkID = nil
		ozrp.Status.RouterID = nil
		return nil
	}

	routers, err := r.OpenZro.Networks.Routers(networkID).List(ctx)
	if isNotFoundErr(err) {
		return done()
	}
	if err != nil {
		logger.Error(erropenZroAPI, "error listing network routers", "err", err)
		return fmt.Errorf("listing network routers: %w", err)
	}

	own, others := splitRouters(routers, ozrp.Status.RouterID, groupID)
	if len(others) > 0 {
		logger.Info("Network is routed by other routing peers, keeping it", "network", networkID, "routers", len(others))
		if err := r.deleteRouters(ctx, networkID, own, logger); err != nil {
			return err
		}
		return done()
	}

	remaining, err := r.deleteNetworkOZResources(ctx, networkID, logger)
	if err != nil {
		return err
	}
	if remaining > 0 {
		return nil
	}

	resources, err := r.OpenZro.Networks.Resources(networkID).List(ctx)
	if isNotFoundErr(err) {
		return done()
	}
	if err != nil {
		logger.Error(erropenZroAPI, "error listing network resources", "err", err)
		return fmt.Errorf("listing network resources: %w", err)
	}
	if len(resources) > 0 {
		logger.Info("Network still has resources not managed by the operator, keeping it",
			"network", networkID, "resources", len(resources))
		if err := r.deleteRouters(ctx, networkID, own, logger); err != nil {
			return err
		}
		return done()
	}

	logger.Info("Deleting openZro Network", "id", networkID)
	if err := r.OpenZro.Networks.Delete(ctx, networkID); err != nil && !isNotFoundErr(err) {
		logger.Error(erropenZroAPI, "error deleting Network", "err", err)
		return fmt.Errorf("deleting network %s: %w", networkID, err)
	}
	return done()
}
