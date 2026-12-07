// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package genesis

import (
	oc "github.com/octelium/octelium-ee/cluster/common/components"
	"github.com/octelium/octelium/apis/main/corev1"
	"github.com/octelium/octelium/apis/main/metav1"
	"github.com/octelium/octelium/cluster/common/vutils"
)

const accessMCPServiceName = "access-mcp.octelium"

func getAccessMCPService() *corev1.Service {
	return &corev1.Service{
		Metadata: &metav1.Metadata{
			Name:        accessMCPServiceName,
			IsSystem:    true,
			DisplayName: "Octelium Access MCP",
			Description: "MCP server for requesting and reviewing access to Services",
		},
		Spec: &corev1.Service_Spec{
			Port:     8080,
			IsPublic: true,
			Mode:     corev1.Service_Spec_MCP,
			Config: &corev1.Service_Spec_Config{
				Type: &corev1.Service_Spec_Config_Mcp{
					Mcp: &corev1.Service_Spec_Config_MCP{
						Endpoint: "/mcp",
					},
				},
			},
		},
		Status: &corev1.Service_Status{
			ManagedService: &corev1.Service_Status_ManagedService{
				Image:              oc.GetImage(oc.AccessMCP, ""),
				ReadOnlyFileSystem: true,
				HealthCheck: &corev1.Service_Status_ManagedService_HealthCheck{
					Type: &corev1.Service_Status_ManagedService_HealthCheck_Grpc{
						Grpc: &corev1.Service_Status_ManagedService_HealthCheck_GRPC{
							Port: vutils.HealthCheckPortManagedService,
						},
					},
				},
			},
		},
	}
}
