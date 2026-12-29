package test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	terrak8s "github.com/gruntwork-io/terratest/modules/k8s"
	"github.com/gruntwork-io/terratest/modules/retry"
	"github.com/stretchr/testify/require"
)

// The rollout tests change every pool of a Zone at once and check that the tenancy function
// replaces the nodes of one pool at a time: at no poll may more than one pool be rolling, and every
// pool must be seen rolling and end up on new nodes.

type rolloutTarget struct {
	// kind of the managed resource that runs a pool's nodes
	kind string
	// status.atProvider field with the cloud lifecycle state, if reported
	stateField string
	// spec.forProvider fields that status.atProvider only shows once their rollout has finished
	fields []string
	// status.atProvider field listing the pool's instances with their stateField, if reported
	nodesField string
}

var (
	awsRolloutTarget = rolloutTarget{kind: NodeGroupKind, stateField: "status",
		fields: []string{"launchTemplate", "version", "releaseVersion"}}
	ociRolloutTarget = rolloutTarget{kind: OCINodePoolKind, stateField: "state", nodesField: "nodes",
		fields: []string{"kubernetesVersion", "nodeSourceDetails", "nodeShape", "nodeShapeConfig"}}
	azureRolloutTarget = rolloutTarget{kind: AzureNodePoolKind, fields: []string{"orchestratorVersion", "osSku", "vmSize"}}

	googleRolloutTarget = rolloutTarget{kind: GoogleNodePoolKind, fields: []string{"version", "nodeLocations", "nodeConfig"}}
)

type rolloutZoneData struct {
	Name, InstanceType, Revision string
	MemoryGB                     int
	Pools                        []string
	Default                      bool
}

type rolloutObject struct {
	Metadata struct {
		Name              string            `json:"name"`
		Labels            map[string]string `json:"labels"`
		Annotations       map[string]string `json:"annotations"`
		DeletionTimestamp *string           `json:"deletionTimestamp"`
	} `json:"metadata"`
	Spec struct {
		ForProvider   map[string]any `json:"forProvider"`
		Unschedulable bool           `json:"unschedulable"`
	} `json:"spec"`
	Status struct {
		AtProvider map[string]any `json:"atProvider"`
		Conditions []struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		} `json:"conditions"`
	} `json:"status"`
}

func (o rolloutObject) condition(conditionType string) bool {
	for _, c := range o.Status.Conditions {
		if c.Type == conditionType {
			return c.Status == "True"
		}
	}
	return false
}

func listRolloutObjects(t *testing.T, cluster *terrak8s.KubectlOptions, kind, selector string) ([]rolloutObject, error) {
	out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", kind, "-l", selector, "-o", "json")
	if err != nil {
		return nil, err
	}
	var list struct {
		Items []rolloutObject `json:"items"`
	}
	if err := json.Unmarshal([]byte(out), &list); err != nil {
		return nil, fmt.Errorf("parse %s list: %w", kind, err)
	}
	return list.Items, nil
}

// rolloutState is one poll of the Zone's node pools and nodes, grouped by tenancy.entigo.com/zone-pool.
type rolloutState struct {
	pools map[string][]rolloutObject
	nodes map[string][]rolloutObject
}

func observeRollout(t *testing.T, cluster *terrak8s.KubectlOptions, target rolloutTarget, zone string) (rolloutState, error) {
	state := rolloutState{pools: map[string][]rolloutObject{}, nodes: map[string][]rolloutObject{}}
	pools, err := listRolloutObjects(t, cluster, target.kind, "crossplane.io/composite="+zone)
	if err != nil {
		return state, err
	}
	for _, p := range pools {
		zonePool := p.Metadata.Annotations[zonePoolKey]
		state.pools[zonePool] = append(state.pools[zonePool], p)
	}
	nodes, err := listRolloutObjects(t, cluster, "nodes", zoneLabelKey+"="+zone)
	if err != nil {
		return state, err
	}
	for _, n := range nodes {
		zonePool := n.Metadata.Labels[zonePoolKey]
		state.nodes[zonePool] = append(state.nodes[zonePool], n)
	}
	return state, nil
}

// rolling returns, for each pool whose node pool resources are replacing nodes, the reason. A pool is
// rolling while it has more than one node pool resource or one of them is being deleted or not settled.
func (s rolloutState) rolling(target rolloutTarget) map[string]string {
	reasons := map[string]string{}
	for zonePool, items := range s.pools {
		if len(items) > 1 {
			reasons[zonePool] = fmt.Sprintf("%d %s", len(items), target.kind)
			continue
		}
		for _, item := range items {
			if reason := unsettledReason(target, item); reason != "" {
				reasons[zonePool] = item.Metadata.Name + ": " + reason
			}
		}
	}
	return reasons
}

// draining returns, for each pool with a node that is cordoned while still Ready, the reason.
func (s rolloutState) draining() map[string]string {
	reasons := map[string]string{}
	for zonePool, nodes := range s.nodes {
		for _, node := range nodes {
			if node.Spec.Unschedulable && node.condition("Ready") {
				reasons[zonePool] = "node " + node.Metadata.Name + " is being drained"
			}
		}
	}
	return reasons
}

func unsettledReason(target rolloutTarget, item rolloutObject) string {
	if item.Metadata.DeletionTimestamp != nil {
		return "being deleted"
	}
	if !item.condition("Ready") || !item.condition("Synced") {
		return "not Ready and Synced"
	}
	if target.stateField != "" {
		if state, _ := item.Status.AtProvider[target.stateField].(string); state != "ACTIVE" {
			return "state " + state
		}
	}
	for _, field := range target.fields {
		desired, found := item.Spec.ForProvider[field]
		if found && !containsJSON(desired, item.Status.AtProvider[field]) {
			return fmt.Sprintf("%s not applied yet: spec %v, provider %v", field, desired, item.Status.AtProvider[field])
		}
	}
	nodes, _ := item.Status.AtProvider[target.nodesField].([]any)
	for _, n := range nodes {
		node, _ := n.(map[string]any)
		if state, _ := node[target.stateField].(string); state != "ACTIVE" && state != "DELETED" {
			return fmt.Sprintf("instance %v state %s", node["name"], state)
		}
	}
	return ""
}

// containsJSON reports whether every value set in desired is the same in observed.
func containsJSON(desired, observed any) bool {
	switch d := desired.(type) {
	case map[string]any:
		o, ok := observed.(map[string]any)
		if !ok {
			return false
		}
		for key, value := range d {
			if !containsJSON(value, o[key]) {
				return false
			}
		}
		return true
	case []any:
		o, ok := observed.([]any)
		if !ok || len(o) != len(d) {
			return false
		}
		for i := range d {
			if !containsJSON(d[i], o[i]) {
				return false
			}
		}
		return true
	default:
		return fmt.Sprint(desired) == fmt.Sprint(observed)
	}
}

func (s rolloutState) nodeNames(zonePool string) []string {
	var names []string
	for _, node := range s.nodes[zonePool] {
		names = append(names, node.Metadata.Name)
	}
	sort.Strings(names)
	return names
}

// replaced reports whether the pool runs only on Ready nodes that are not among the initial ones.
func (s rolloutState) replaced(zonePool string, initial []string) error {
	nodes := s.nodes[zonePool]
	if len(nodes) == 0 {
		return fmt.Errorf("pool %s has no nodes", zonePool)
	}
	for _, node := range nodes {
		if slices.Contains(initial, node.Metadata.Name) {
			return fmt.Errorf("pool %s still has initial node %s", zonePool, node.Metadata.Name)
		}
		if !node.condition("Ready") {
			return fmt.Errorf("pool %s node %s not Ready", zonePool, node.Metadata.Name)
		}
	}
	return nil
}

// watchRollout polls until done succeeds and fails as soon as two pools roll at the same time.
// Every pool has to be seen rolling, so that the rollout really happened during the watch.
func watchRollout(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions, target rolloutTarget, zone string,
	zonePools []string, done func(rolloutState) error) {
	t.Helper()
	seen := map[string]bool{}
	drains := drainTracker{}
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("zone %s rollout", zone), retriesBeforeDeadline(t, rolloutRetries),
		rolloutPollInterval, func() (string, error) {
			if ctx.Err() != nil {
				t.Skip("another suite failed")
			}
			state, err := observeRollout(t, cluster, target, zone)
			if err != nil {
				return "", err
			}
			rolling, draining := state.rolling(target), state.draining()
			replacing := drains.replacing(rolling, draining, time.Now())
			if len(replacing) > 1 {
				return "", retry.FatalError{Underlying: fmt.Errorf(
					"more than one pool rolls at the same time: resources %v, nodes %v", rolling, draining)}
			}
			maps.Copy(draining, rolling)
			for zonePool, reason := range draining {
				if !seen[zonePool] {
					t.Logf("zone %s pool %s started rolling: %s", zone, zonePool, reason)
				}
				seen[zonePool] = true
			}
			if len(draining) > 0 {
				return "", fmt.Errorf("rolling: %v", draining)
			}
			return "", done(state)
		})
	require.NoError(t, err, "rollout of zone %s failed", zone)
	for _, zonePool := range zonePools {
		require.True(t, seen[zonePool], "pool %s of zone %s was never seen rolling", zonePool, zone)
	}
}

// drainTracker tells apart the nodes a pool still drains after its node pool resources have settled.
// Briefly that's the old node of a finished rollout, longer a rollout the resources don't show, e.g.
// OKE node cycling that continues after the node pool is reported ACTIVE.
type drainTracker map[string]time.Time

// replacing returns the rolling pools and the pools that have drained nodes for rolloutDrainGrace
// after their resources settled.
func (d drainTracker) replacing(rolling, draining map[string]string, now time.Time) map[string]string {
	replacing := maps.Clone(rolling)
	for zonePool := range d {
		if _, ok := draining[zonePool]; !ok || rolling[zonePool] != "" {
			delete(d, zonePool)
		}
	}
	for zonePool, reason := range draining {
		if rolling[zonePool] != "" {
			continue
		}
		if _, ok := d[zonePool]; !ok {
			d[zonePool] = now
		}
		if now.Sub(d[zonePool]) >= rolloutDrainGrace {
			replacing[zonePool] = reason
		}
	}
	return replacing
}

// retriesBeforeDeadline limits the retries so that the wait fails before the go test timeout.
func retriesBeforeDeadline(t *testing.T, retries int) int {
	deadline, ok := t.Deadline()
	if !ok {
		return retries
	}
	return max(1, min(retries, int((time.Until(deadline)-rolloutDeadlineMargin)/rolloutPollInterval)))
}

// waitRolloutSettled waits until every pool has one settled node pool resource and a Ready node.
func waitRolloutSettled(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions, target rolloutTarget, zone string,
	zonePools []string) rolloutState {
	t.Helper()
	var state rolloutState
	_, err := retry.DoWithRetryE(t, fmt.Sprintf("zone %s settled", zone), retriesBeforeDeadline(t, rolloutSetupRetries),
		rolloutPollInterval, func() (string, error) {
			if ctx.Err() != nil {
				t.Skip("another suite failed")
			}
			var err error
			if state, err = observeRollout(t, cluster, target, zone); err != nil {
				return "", err
			}
			return "", settledError(state, target, zonePools)
		})
	require.NoError(t, err, "zone %s did not settle", zone)
	return state
}

func settledError(state rolloutState, target rolloutTarget, zonePools []string) error {
	if rolling := state.rolling(target); len(rolling) > 0 {
		return fmt.Errorf("rolling: %v", rolling)
	}
	if draining := state.draining(); len(draining) > 0 {
		return fmt.Errorf("draining: %v", draining)
	}
	for _, zonePool := range zonePools {
		if len(state.pools[zonePool]) != 1 {
			return fmt.Errorf("pool %s has %d %s", zonePool, len(state.pools[zonePool]), target.kind)
		}
		ready := false
		for _, node := range state.nodes[zonePool] {
			if !node.condition("Ready") {
				return fmt.Errorf("pool %s node %s not Ready", zonePool, node.Metadata.Name)
			}
			ready = true
		}
		if !ready {
			return fmt.Errorf("pool %s has no nodes", zonePool)
		}
	}
	return nil
}

// recreateRolloutZone starts from a fresh Zone, so that a Zone left over by an earlier run doesn't
// roll while it's applied.
func recreateRolloutZone(t *testing.T, cluster *terrak8s.KubectlOptions, target rolloutTarget, template string, data rolloutZoneData) {
	t.Helper()
	cleanupDeleteAndWait(t, cluster, ZoneKind, data.Name, rolloutCleanupRetries)
	waitNoResourcesByLabel(t, cluster, target.kind, data.Name, rolloutCleanupRetries, 10*time.Second)
	applyTemplate(t, cluster, template, data)
}

func zonePoolNames(zone string, pools []string) []string {
	var names []string
	for _, pool := range pools {
		names = append(names, zone+"-"+pool)
	}
	return names
}

func initialNodes(state rolloutState, zonePools []string) map[string][]string {
	nodes := map[string][]string{}
	for _, zonePool := range zonePools {
		nodes[zonePool] = state.nodeNames(zonePool)
	}
	return nodes
}

// testZoneRollout covers the EKS rollouts: a launch template change that EKS rolls in place and an
// instance type change that replaces the NodeGroups.
func testZoneRollout(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions) {
	data := rolloutZoneData{Name: ZoneRolloutName, InstanceType: ZoneRolloutInstanceType, Revision: "1", Pools: ZoneRolloutPools}
	zonePools := zonePoolNames(data.Name, data.Pools)
	// Registered on the parent test, a subtest's cleanup would delete the Zone before the rollouts.
	t.Cleanup(func() {
		_, _ = terrak8s.RunKubectlAndGetOutputE(t, cluster, "delete", ZoneKind, data.Name, "--ignore-not-found", "--wait=false")
	})

	t.Run("setup", func(t *testing.T) {
		recreateRolloutZone(t, cluster, awsRolloutTarget, ZoneRolloutTemplate, data)
		waitSyncedAndReady(t, cluster, ZoneKind, data.Name, 90, 10*time.Second)
		waitRolloutSettled(t, ctx, cluster, awsRolloutTarget, data.Name, zonePools)
	})
	if t.Failed() {
		return
	}

	t.Run("launch-template", func(t *testing.T) {
		initial := initialNodes(waitRolloutSettled(t, ctx, cluster, awsRolloutTarget, data.Name, zonePools), zonePools)
		data.Revision = "2"
		applyTemplate(t, cluster, ZoneRolloutTemplate, data)
		watchRollout(t, ctx, cluster, awsRolloutTarget, data.Name, zonePools, func(state rolloutState) error {
			if err := settledError(state, awsRolloutTarget, zonePools); err != nil {
				return err
			}
			for _, zonePool := range zonePools {
				if err := state.replaced(zonePool, initial[zonePool]); err != nil {
					return err
				}
			}
			return nil
		})
	})
	if t.Failed() {
		return
	}

	t.Run("instance-type", func(t *testing.T) {
		initial := initialNodes(waitRolloutSettled(t, ctx, cluster, awsRolloutTarget, data.Name, zonePools), zonePools)
		data.InstanceType = ZoneRolloutNewInstanceType
		applyTemplate(t, cluster, ZoneRolloutTemplate, data)
		watchRollout(t, ctx, cluster, awsRolloutTarget, data.Name, zonePools, func(state rolloutState) error {
			if err := settledError(state, awsRolloutTarget, zonePools); err != nil {
				return err
			}
			for _, zonePool := range zonePools {
				if err := state.replaced(zonePool, initial[zonePool]); err != nil {
					return err
				}
				instanceTypes := fmt.Sprint(state.pools[zonePool][0].Spec.ForProvider["instanceTypes"])
				if !strings.Contains(instanceTypes, ZoneRolloutNewInstanceType) {
					return fmt.Errorf("pool %s NodeGroup has instance types %s", zonePool, instanceTypes)
				}
				for _, node := range state.nodes[zonePool] {
					if got := node.Metadata.Labels["node.kubernetes.io/instance-type"]; got != ZoneRolloutNewInstanceType {
						return fmt.Errorf("pool %s node %s is %s", zonePool, node.Metadata.Name, got)
					}
				}
			}
			return nil
		})
	})
}

// ociZoneMemoryGB returns the memory the OCI Zone runs with, so that applying it doesn't undo the
// change of an earlier rollout test.
func ociZoneMemoryGB(t *testing.T, cluster *terrak8s.KubectlOptions) int {
	t.Helper()
	out, err := terrak8s.RunKubectlAndGetOutputE(t, cluster, "get", ZoneKind, OCIZoneName, "--ignore-not-found", "-o",
		fmt.Sprintf(`jsonpath={.spec.pools[?(@.name=="%s")].requirements[?(@.key=="oci/memory-gb")].value}`, OCIZonePool))
	require.NoError(t, err, "read the memory of zone %s", OCIZoneName)
	if strings.TrimSpace(out) == fmt.Sprint(OCIZoneRolloutMemoryGB) {
		return OCIZoneRolloutMemoryGB
	}
	return OCIZoneMemoryGB
}

// testOCIZoneRollout covers OKE node cycling: it switches the memory of every pool of the OCI Zone,
// which cycles their nodes.
func testOCIZoneRollout(t *testing.T, ctx context.Context, cluster *terrak8s.KubectlOptions) {
	zonePools := zonePoolNames(OCIZoneName, OCIZonePools)
	initial := initialNodes(waitRolloutSettled(t, ctx, cluster, ociRolloutTarget, OCIZoneName, zonePools), zonePools)
	data := rolloutZoneData{Name: OCIZoneName, MemoryGB: OCIZoneRolloutMemoryGB, Pools: OCIZonePools, Default: true}
	if ociZoneMemoryGB(t, cluster) == OCIZoneRolloutMemoryGB {
		data.MemoryGB = OCIZoneMemoryGB
	}
	applyTemplate(t, cluster, OCIZoneTemplate, data)
	watchRollout(t, ctx, cluster, ociRolloutTarget, OCIZoneName, zonePools, func(state rolloutState) error {
		if err := settledError(state, ociRolloutTarget, zonePools); err != nil {
			return err
		}
		for _, zonePool := range zonePools {
			if err := state.replaced(zonePool, initial[zonePool]); err != nil {
				return err
			}
		}
		return nil
	})
}
