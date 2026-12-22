// SPDX-License-Identifier: GPL-3.0-or-later

package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"text/tabwriter"
	"time"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/spf13/cobra"
)

const blockedNodeKind = "BlockedNode"

func nodeCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "node",
		Short: "Block and unblock nodes",
	}
	cmd.AddCommand(nodeBlockCmd(), nodeUnblockCmd())
	return cmd
}

func nodeBlockCmd() *cobra.Command {
	var reason string
	cmd := &cobra.Command{
		Use:   "block <node id>",
		Short: "Make the mesh refuse a node, for example after somebody took it over",
		Long: `Make the mesh refuse a node until it is unblocked.

The control plane ends the node's connection and refuses its registration. All other
agents close their connections with the node, in both directions, and refuse new ones.
An agent without a connection to the control plane learns this when it connects again.`,
		Example: `  omnimeshctl node block node-7 --reason "stolen laptop"
  omnimeshctl get blockednodes`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			return runNodeBlock(args[0], reason)
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why the node is blocked, shown by \"get blockednodes\"")
	return cmd
}

func nodeUnblockCmd() *cobra.Command {
	return &cobra.Command{
		Use:     "unblock <node id>",
		Short:   "Let a blocked node register again",
		Example: `  omnimeshctl node unblock node-7`,
		Args:    cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := runDelete(blockedNodeKind, args[0], false); err != nil {
				return err
			}
			fmt.Println("A running agent connects again by itself. One that was started while the node was blocked has stopped: start it again.")
			return nil
		},
	}
}

func runNodeBlock(nodeID, reason string) error {
	spec, err := json.Marshal(map[string]string{"reason": reason})
	if err != nil {
		return fmt.Errorf("block node: %w", err)
	}
	client, conn, err := newClient()
	if err != nil {
		return err
	}
	defer conn.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	resp, err := client.ApplyResource(ctx, &omnimeshv1.ApplyResourceRequest{Resource: &omnimeshv1.Resource{
		ApiVersion: "core.omnimesh.io/v1",
		Kind:       blockedNodeKind,
		Metadata:   &omnimeshv1.ResourceMetadata{Name: nodeID},
		Spec:       spec,
	}})
	if err != nil {
		return fmt.Errorf("block node %s: %w", nodeID, err)
	}
	fmt.Printf("%s/%s applied\n", blockedNodeKind, nodeID)
	printWarnings(resp.Warnings)
	fmt.Print(`
The node keeps its SPIRE identities. If somebody took it over, end them too:
  1. Find the SPIFFE ID of its SPIRE agent:  spire-server agent list
  2. Ban that agent:                         spire-server agent ban -spiffeID <id>
  3. Delete the node's own SPIRE entry, if it has one.
`)
	return nil
}

func printWarnings(warnings []string) {
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "Warning:", w)
	}
}

func printBlockedNodes(resources []*omnimeshv1.Resource) error {
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NODE\tBLOCKED AT\tREASON")
	for _, r := range resources {
		var spec struct {
			Reason    string `json:"reason"`
			BlockedAt string `json:"blockedAt"`
		}
		if err := json.Unmarshal(r.Spec, &spec); err != nil {
			return fmt.Errorf("read blocked node %s: %w", r.Metadata.Name, err)
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", r.Metadata.Name, spec.BlockedAt, spec.Reason)
	}
	return w.Flush()
}
