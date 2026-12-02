// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package enterprise

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"net/url"
	"regexp"
	"strings"
	"unicode"

	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/main/metav1"
	apisrvcommon "github.com/octelium/octelium/cluster/apiserver/apiserver/common"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/serr"
	"github.com/octelium/octelium/cluster/common/apivalidation"
	"github.com/octelium/octelium/cluster/common/grpcutils"
	"github.com/octelium/octelium/cluster/common/urscsrv"
	"github.com/octelium/octelium/pkg/common/pbutils"
)

const maxSecretStoreStringBytes = 512

const maxSecretStoreTrustedCAs = 16

var secretStoreAzureTenantIDRegex = regexp.MustCompile(`^[0-9A-Za-z.-]+$`)
var secretStoreAzureKeyRegex = regexp.MustCompile(`^[0-9A-Za-z-]{1,127}$`)
var secretStoreAWSRegionRegex = regexp.MustCompile(`^[a-z]+(-[a-z]+)+-[0-9]+$`)
var secretStoreAWSKMSARNRegex = regexp.MustCompile(`^arn:aws[a-z-]*:kms:([^:]*):[0-9]{12}:(.+)$`)
var secretStoreAWSKMSKeyIDRegex = regexp.MustCompile(`^([0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}|mrk-[0-9a-f]{32})$`)
var secretStoreAWSKMSAliasRegex = regexp.MustCompile(`^alias/[A-Za-z0-9/_-]{1,250}$`)
var secretStoreAWSRoleARNRegex = regexp.MustCompile(`^arn:aws[a-z-]*:iam::[0-9]{12}:role/\S+$`)
var secretStoreGCPProjectIDRegex = regexp.MustCompile(`^[a-z][a-z0-9-]{4,28}[a-z0-9]$`)
var secretStoreGCPLocationRegex = regexp.MustCompile(`^[a-z][a-z0-9-]*[a-z0-9]$`)
var secretStoreGCPKMSNameRegex = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,63}$`)
var secretStoreVaultNameRegex = regexp.MustCompile(`^\w([\w.-]*\w)?$`)

var secretStoreVaultReservedNamespaces = map[string]bool{
	"root":      true,
	"sys":       true,
	"audit":     true,
	"auth":      true,
	"cubbyhole": true,
	"identity":  true,
}

func (s *Server) GetSecretStore(ctx context.Context, req *metav1.GetOptions) (*enterprisev1.SecretStore, error) {
	if err := apivalidation.CheckGetOptions(req, &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	ret, err := s.octeliumC.EnterpriseC().GetSecretStore(ctx, apivalidation.GetOptionsToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	return ret, nil
}

func (s *Server) UpdateSecretStore(ctx context.Context, req *enterprisev1.SecretStore) (*enterprisev1.SecretStore, error) {
	if err := validateSecretStore(req); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.EnterpriseC().GetSecretStore(ctx, apivalidation.ObjectToRGetOptions(req))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	statusType, err := getSecretStoreStatusType(req.Spec)
	if err != nil {
		return nil, err
	}

	apisrvcommon.MetadataUpdate(item.Metadata, req.Metadata)
	item.Spec = req.Spec
	if item.Status == nil {
		item.Status = &enterprisev1.SecretStore_Status{}
	}
	item.Status.Type = statusType

	item, err = s.octeliumC.EnterpriseC().UpdateSecretStore(ctx, item)
	if err != nil {
		return nil, serr.K8sInternal(err)
	}

	return item, nil
}

func (s *Server) ListSecretStore(ctx context.Context, req *enterprisev1.ListSecretStoreOptions) (*enterprisev1.SecretStoreList, error) {
	if req == nil {
		req = &enterprisev1.ListSecretStoreOptions{}
	}

	itemList, err := s.octeliumC.EnterpriseC().ListSecretStore(ctx, urscsrv.GetPublicListOptions(req))
	if err != nil {
		return nil, serr.InternalWithErr(err)
	}

	return itemList, nil
}

func (s *Server) SynchronizeSecretStore(ctx context.Context,
	req *enterprisev1.SynchronizeSecretStoreRequest) (*enterprisev1.SynchronizeSecretStoreResponse, error) {

	if err := apivalidation.CheckObjectRef(req.GetSecretStoreRef(), &apivalidation.CheckGetOptionsOpts{}); err != nil {
		return nil, err
	}

	item, err := s.octeliumC.EnterpriseC().GetSecretStore(ctx,
		apivalidation.ObjectReferenceToRGetOptions(req.SecretStoreRef))
	if err != nil {
		return nil, serr.K8sNotFoundOrInternalWithErr(err)
	}

	if item.Status.Synchronization != nil &&
		item.Status.Synchronization.State == enterprisev1.SecretStore_Status_Synchronization_SYNCING {
		return nil, grpcutils.InvalidArg("SecretStore is already SYNCING")
	}

	item.Status.Synchronization = &enterprisev1.SecretStore_Status_Synchronization{
		CreatedAt: pbutils.Now(),
		State:     enterprisev1.SecretStore_Status_Synchronization_SYNC_REQUESTED,
	}

	if _, err := s.octeliumC.EnterpriseC().UpdateSecretStore(ctx, item); err != nil {
		return nil, serr.K8sInternal(err)
	}

	return &enterprisev1.SynchronizeSecretStoreResponse{}, nil
}

func validateSecretStore(req *enterprisev1.SecretStore) error {
	if req == nil {
		return grpcutils.InvalidArg("Nil SecretStore")
	}

	if err := apivalidation.ValidateCommon(req, &apivalidation.ValidateCommonOpts{
		ValidateMetadataOpts: apivalidation.ValidateMetadataOpts{
			RequireName: true,
		},
	}); err != nil {
		return err
	}

	return validateSecretStoreSpec(req.Spec)
}

func validateSecretStoreSpec(spec *enterprisev1.SecretStore_Spec) error {
	if spec == nil {
		return grpcutils.InvalidArg("SecretStore spec must be set")
	}

	if spec.Type == nil {
		return grpcutils.InvalidArg("SecretStore type must be set")
	}

	switch typ := spec.Type.(type) {
	case *enterprisev1.SecretStore_Spec_AzureKeyVault_:
		if typ.AzureKeyVault == nil {
			return grpcutils.InvalidArg("Nil Azure Key Vault SecretStore spec")
		}
		if err := validateSecretStoreString(typ.AzureKeyVault.ClientID, true, "Azure Key Vault clientID"); err != nil {
			return err
		}
		if err := validateSecretStoreString(typ.AzureKeyVault.TenantID, true, "Azure Key Vault tenantID"); err != nil {
			return err
		}
		if !secretStoreAzureTenantIDRegex.MatchString(typ.AzureKeyVault.TenantID) {
			return grpcutils.InvalidArg("Invalid Azure Key Vault tenantID")
		}
		if err := validateSecretStoreAzureVaultURL(typ.AzureKeyVault.VaultURL); err != nil {
			return err
		}
		if err := validateSecretStoreString(typ.AzureKeyVault.Key, true, "Azure Key Vault key"); err != nil {
			return err
		}
		if !secretStoreAzureKeyRegex.MatchString(typ.AzureKeyVault.Key) {
			return grpcutils.InvalidArg("Invalid Azure Key Vault key: it must be the key name only")
		}

	case *enterprisev1.SecretStore_Spec_HashicorpVault_:
		if typ.HashicorpVault == nil {
			return grpcutils.InvalidArg("Nil HashiCorp Vault SecretStore spec")
		}
		if err := validateSecretStoreVaultAddress(typ.HashicorpVault.Address); err != nil {
			return err
		}
		if err := validateSecretStoreString(typ.HashicorpVault.Role, true, "HashiCorp Vault role"); err != nil {
			return err
		}
		if !secretStoreVaultNameRegex.MatchString(typ.HashicorpVault.Role) {
			return grpcutils.InvalidArg("Invalid HashiCorp Vault role: it must be the role name only")
		}
		if err := validateSecretStoreString(typ.HashicorpVault.Key, true, "HashiCorp Vault key"); err != nil {
			return err
		}
		if !secretStoreVaultNameRegex.MatchString(typ.HashicorpVault.Key) {
			return grpcutils.InvalidArg("Invalid HashiCorp Vault key: it must be the Transit key name only")
		}
		if err := validateSecretStoreString(typ.HashicorpVault.Namespace, false, "HashiCorp Vault namespace"); err != nil {
			return err
		}
		if err := validateSecretStoreVaultNamespace(typ.HashicorpVault.Namespace); err != nil {
			return err
		}
		if err := validateSecretStoreVaultMount(typ.HashicorpVault.AuthMount, "HashiCorp Vault authMount"); err != nil {
			return err
		}
		if err := validateSecretStoreVaultMount(typ.HashicorpVault.TransitMount, "HashiCorp Vault transitMount"); err != nil {
			return err
		}
		if len(typ.HashicorpVault.TrustedCAs) > maxSecretStoreTrustedCAs {
			return grpcutils.InvalidArg("Too many HashiCorp Vault trustedCAs")
		}
		for _, ca := range typ.HashicorpVault.TrustedCAs {
			if err := validateSecretStoreTrustedCA(ca); err != nil {
				return err
			}
		}

	case *enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService_:
		if typ.GoogleCloudKeyManagementService == nil {
			return grpcutils.InvalidArg("Nil Google Cloud KMS SecretStore spec")
		}
		if err := validateSecretStoreString(typ.GoogleCloudKeyManagementService.Project, true, "Google Cloud KMS project"); err != nil {
			return err
		}
		if !secretStoreGCPProjectIDRegex.MatchString(typ.GoogleCloudKeyManagementService.Project) {
			return grpcutils.InvalidArg("Invalid Google Cloud KMS project: it must be a project ID (e.g. my-project)")
		}
		if err := validateSecretStoreString(typ.GoogleCloudKeyManagementService.Location, true, "Google Cloud KMS location"); err != nil {
			return err
		}
		if !secretStoreGCPLocationRegex.MatchString(typ.GoogleCloudKeyManagementService.Location) {
			return grpcutils.InvalidArg("Invalid Google Cloud KMS location: it must be a location ID (e.g. global or europe-west1)")
		}
		if err := validateSecretStoreString(typ.GoogleCloudKeyManagementService.KeyRing, true, "Google Cloud KMS keyRing"); err != nil {
			return err
		}
		if !secretStoreGCPKMSNameRegex.MatchString(typ.GoogleCloudKeyManagementService.KeyRing) {
			return grpcutils.InvalidArg("Invalid Google Cloud KMS keyRing: it must be the key ring ID only")
		}
		if err := validateSecretStoreString(typ.GoogleCloudKeyManagementService.Key, true, "Google Cloud KMS key"); err != nil {
			return err
		}
		if !secretStoreGCPKMSNameRegex.MatchString(typ.GoogleCloudKeyManagementService.Key) {
			return grpcutils.InvalidArg("Invalid Google Cloud KMS key: it must be the key ID only")
		}

	case *enterprisev1.SecretStore_Spec_AwsKeyManagementService:
		if typ.AwsKeyManagementService == nil {
			return grpcutils.InvalidArg("Nil AWS KMS SecretStore spec")
		}
		if err := validateSecretStoreString(typ.AwsKeyManagementService.KeyID, true, "AWS KMS keyID"); err != nil {
			return err
		}
		if err := validateSecretStoreString(typ.AwsKeyManagementService.Region, true, "AWS KMS region"); err != nil {
			return err
		}
		if !secretStoreAWSRegionRegex.MatchString(typ.AwsKeyManagementService.Region) {
			return grpcutils.InvalidArg("Invalid AWS KMS region: it must be a region code (e.g. us-east-1)")
		}
		if err := validateSecretStoreAWSKMSKeyID(typ.AwsKeyManagementService.KeyID, typ.AwsKeyManagementService.Region); err != nil {
			return err
		}
		if err := validateSecretStoreString(typ.AwsKeyManagementService.RoleARN, false, "AWS KMS roleARN"); err != nil {
			return err
		}
		if typ.AwsKeyManagementService.RoleARN != "" && !secretStoreAWSRoleARNRegex.MatchString(typ.AwsKeyManagementService.RoleARN) {
			return grpcutils.InvalidArg("Invalid AWS KMS roleARN")
		}

	case *enterprisev1.SecretStore_Spec_Kubernetes_:
		if typ.Kubernetes == nil {
			return grpcutils.InvalidArg("Nil Kubernetes SecretStore spec")
		}

	default:
		return grpcutils.InvalidArg("Unsupported SecretStore type")
	}

	return nil
}

func getSecretStoreStatusType(spec *enterprisev1.SecretStore_Spec) (enterprisev1.SecretStore_Status_Type, error) {
	if err := validateSecretStoreSpec(spec); err != nil {
		return enterprisev1.SecretStore_Status_TYPE_UNKNOWN, err
	}

	switch spec.Type.(type) {
	case *enterprisev1.SecretStore_Spec_AzureKeyVault_:
		return enterprisev1.SecretStore_Status_TYPE_AZURE_KEY_VAULT, nil
	case *enterprisev1.SecretStore_Spec_HashicorpVault_:
		return enterprisev1.SecretStore_Status_TYPE_HASHICORP_VAULT, nil
	case *enterprisev1.SecretStore_Spec_GoogleCloudKeyManagementService_:
		return enterprisev1.SecretStore_Status_TYPE_GCP_KMS, nil
	case *enterprisev1.SecretStore_Spec_AwsKeyManagementService:
		return enterprisev1.SecretStore_Status_TYPE_AWS_KMS, nil
	case *enterprisev1.SecretStore_Spec_Kubernetes_:
		return enterprisev1.SecretStore_Status_KUBERNETES, nil
	default:
		return enterprisev1.SecretStore_Status_TYPE_UNKNOWN, grpcutils.InvalidArg("Unsupported SecretStore type")
	}
}

func validateSecretStoreString(v string, required bool, field string) error {
	if strings.TrimSpace(v) == "" {
		if required {
			return grpcutils.InvalidArg("%s is required", field)
		}
		return nil
	}

	if len(v) > maxSecretStoreStringBytes {
		return grpcutils.InvalidArg("%s is too long", field)
	}

	return nil
}

func validateSecretStoreURL(v string, field string) error {
	if err := validateSecretStoreString(v, true, field); err != nil {
		return err
	}

	parsed, err := url.Parse(v)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return grpcutils.InvalidArg("Invalid %s", field)
	}

	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return grpcutils.InvalidArg("Invalid %s scheme", field)
	}

	return nil
}

func validateSecretStoreVaultAddress(v string) error {
	if err := validateSecretStoreURL(v, "HashiCorp Vault address"); err != nil {
		return err
	}

	parsed, _ := url.Parse(v)
	if parsed.User != nil || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" {
		return grpcutils.InvalidArg("HashiCorp Vault address must only be the URL of the Vault server (e.g. https://vault.example.com:8200)")
	}

	return nil
}

func validateSecretStoreVaultNamespace(v string) error {
	if v == "" {
		return nil
	}

	for _, segment := range strings.Split(strings.TrimSuffix(v, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." ||
			secretStoreVaultReservedNamespaces[segment] ||
			strings.IndexFunc(segment, isInvalidSecretStoreVaultNamespaceRune) >= 0 {
			return grpcutils.InvalidArg("Invalid HashiCorp Vault namespace: it must be a namespace path (e.g. admin or admin/team)")
		}
	}

	return nil
}

func isInvalidSecretStoreVaultNamespaceRune(r rune) bool {
	return unicode.IsSpace(r) || unicode.IsControl(r)
}

func validateSecretStoreVaultMount(v string, field string) error {
	if err := validateSecretStoreString(v, false, field); err != nil {
		return err
	}
	if v == "" {
		return nil
	}

	mount := strings.Trim(strings.TrimSpace(v), "/")
	if mount == "" {
		return grpcutils.InvalidArg("Invalid %s", field)
	}

	for _, segment := range strings.Split(mount, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return grpcutils.InvalidArg("Invalid %s", field)
		}
	}

	return nil
}

func validateSecretStoreTrustedCA(ca string) error {
	block, rest := pem.Decode([]byte(ca))
	if block == nil || block.Type != "CERTIFICATE" {
		return grpcutils.InvalidArg("Every HashiCorp Vault trustedCA must be a PEM-encoded certificate")
	}

	if len(strings.TrimSpace(string(rest))) > 0 {
		return grpcutils.InvalidArg("Every HashiCorp Vault trustedCA must contain a single certificate")
	}

	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		return grpcutils.InvalidArg("Could not parse the HashiCorp Vault trustedCA certificate")
	}

	return nil
}

func validateSecretStoreAzureVaultURL(v string) error {
	if err := validateSecretStoreURL(v, "Azure Key Vault vaultURL"); err != nil {
		return err
	}

	parsed, _ := url.Parse(v)
	if parsed.Scheme != "https" {
		return grpcutils.InvalidArg("Azure Key Vault vaultURL must be an https URL")
	}

	if parsed.User != nil || parsed.Port() != "" ||
		parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" ||
		(parsed.Path != "" && parsed.Path != "/") {
		return grpcutils.InvalidArg("Azure Key Vault vaultURL must only be the URL of the vault (e.g. https://myvault.vault.azure.net)")
	}

	return nil
}

func validateSecretStoreAWSKMSKeyID(keyID, region string) error {
	resource := keyID
	if strings.HasPrefix(keyID, "arn:") {
		m := secretStoreAWSKMSARNRegex.FindStringSubmatch(keyID)
		if m == nil {
			return grpcutils.InvalidArg("Invalid AWS KMS keyID: it must be a key ID, key ARN, alias name or alias ARN")
		}
		if m[1] != region {
			return grpcutils.InvalidArg("The AWS KMS keyID is in the region %q, not in %q", m[1], region)
		}
		resource = m[2]

		if keyResource, ok := strings.CutPrefix(resource, "key/"); ok {
			if !secretStoreAWSKMSKeyIDRegex.MatchString(keyResource) {
				return grpcutils.InvalidArg("Invalid AWS KMS keyID: it must be a key ID, key ARN, alias name or alias ARN")
			}
			return nil
		}
	}

	if strings.HasPrefix(resource, "alias/") {
		if strings.HasPrefix(resource, "alias/aws/") {
			return grpcutils.InvalidArg("Invalid AWS KMS keyID: AWS managed keys cannot be used")
		}
		if !secretStoreAWSKMSAliasRegex.MatchString(resource) {
			return grpcutils.InvalidArg("Invalid AWS KMS keyID: it must be a key ID, key ARN, alias name or alias ARN")
		}
		return nil
	}

	if !secretStoreAWSKMSKeyIDRegex.MatchString(resource) {
		return grpcutils.InvalidArg("Invalid AWS KMS keyID: it must be a key ID, key ARN, alias name or alias ARN")
	}

	return nil
}
