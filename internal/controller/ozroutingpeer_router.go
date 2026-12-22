package controller

import (
	"strings"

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
