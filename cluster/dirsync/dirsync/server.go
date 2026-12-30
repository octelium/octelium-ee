// Copyright (c) 2025-present Octelium Labs, LLC. All rights reserved.
//
// This software is licensed under the Octelium Enterprise Source-Available License.
// Commercial and production use is strictly prohibited without a valid
// Commercial Agreement from Octelium Labs, LLC.
//
// See the LICENSE file in the repository root for full license text.

package dirsync

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	metricsee "github.com/octelium/octelium-ee/cluster/common/metrics"
	"github.com/octelium/octelium-ee/cluster/common/octeliumc"
	"github.com/octelium/octelium-ee/cluster/common/watchers"
	dpctl "github.com/octelium/octelium-ee/cluster/dirsync/dirsync/controllers/directoryproviders"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/googleworkspace"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/keycloak"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/metricutils"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares"
	"github.com/octelium/octelium-ee/cluster/dirsync/dirsync/middlewares/auth"
	dpwatcher "github.com/octelium/octelium-ee/cluster/dirsync/dirsync/watcher"
	"github.com/octelium/octelium/apis/main/enterprisev1"
	"github.com/octelium/octelium/apis/rsc/rmetav1"
	"github.com/octelium/octelium/cluster/apiserver/apiserver/admin"
	"github.com/octelium/octelium/cluster/common/commoninit"
	"github.com/octelium/octelium/cluster/common/healthcheck"
	"github.com/octelium/octelium/cluster/common/httputils"
	"github.com/octelium/octelium/cluster/common/vutils"
	"github.com/octelium/octelium/pkg/common/pbutils"
	"github.com/octelium/octelium/pkg/grpcerr"
	"github.com/pkg/errors"
	"go.uber.org/zap"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type server struct {
	octeliumC octeliumc.ClientInterface
	coreSrv   *admin.Server
	dpMap     struct {
		sync.RWMutex
		dpMap map[string]*enterprisev1.DirectoryProvider
	}
	userLocks       [256]sync.Mutex
	renameGroupLock sync.Mutex
}

func newServer(ctx context.Context,
	octeliumC octeliumc.ClientInterface) (*server, error) {

	coreSrv, err := admin.NewServer(ctx, &admin.Opts{
		OcteliumC:  octeliumC,
		IsEmbedded: true,
	})
	if err != nil {
		return nil, err
	}

	ret := &server{
		octeliumC: octeliumC,
		coreSrv:   coreSrv,
		dpMap: struct {
			sync.RWMutex
			dpMap map[string]*enterprisev1.DirectoryProvider
		}{
			dpMap: make(map[string]*enterprisev1.DirectoryProvider),
		},
	}

	return ret, nil
}

func (s *server) SetDirectoryProvider(dp *enterprisev1.DirectoryProvider) {
	s.dpMap.Lock()
	s.dpMap.dpMap[dp.Metadata.Uid] = dp
	s.dpMap.Unlock()
}

func (s *server) DeleteDirectoryProvider(dp *enterprisev1.DirectoryProvider) {
	s.dpMap.Lock()
	delete(s.dpMap.dpMap, dp.Metadata.Uid)
	s.dpMap.Unlock()
}

func (s *server) run(ctx context.Context) error {

	handler, err := s.getHTTPHandler(ctx)
	if err != nil {
		return err
	}

	srv := &http.Server{
		Handler:      handler,
		Addr:         vutils.ManagedServiceAddr,
		WriteTimeout: 15 * time.Second,
		ReadTimeout:  15 * time.Second,
	}

	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			zap.L().Error("SCIM server failed", zap.Error(err))
		}
	}()

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(shutdownCtx)
	}()

	return nil
}

const maxItemsPerPage = 300

func (s *server) handleServiceProviderConfig(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")

	res := &serviceProviderConfig{
		Schemas: []string{"urn:ietf:params:scim:schemas:core:2.0:ServiceProviderConfig"},
		Patch: serviceProviderConfigPatch{
			Supported: true,
		},
		Bulk: serviceProviderConfigBulk{
			Supported:      false,
			MaxOperations:  1000,
			MaxPayloadSize: 1 << 20,
		},
		Filter: serviceProviderConfigFilter{
			Supported:  true,
			MaxResults: maxItemsPerPage,
		},
		ChangePassword: serviceProviderConfigChangePassword{
			Supported: false,
		},
		Sort: serviceProviderConfigSort{
			Supported: false,
		},
		Etag: serviceProviderConfigEtag{
			Supported: false,
		},
		AuthenticationSchemes: []serviceProviderConfigAuthenticationScheme{
			{
				Type:        "oauthbearertoken",
				Name:        "Bearer Token Authentication",
				Primary:     true,
				SpecURI:     "https://www.rfc-editor.org/rfc/rfc6750",
				Description: "Authentication using a static OAuth 2.0 Bearer Token",
			},
		},
	}

	resBytes, err := json.Marshal(res)
	if err != nil {
		s.setErrorInternal(w, err)
		return
	}

	w.Write(resBytes)
}

func (s *server) handleSchemas(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")

	resources := []schemasResponseResource{
		{
			Schemas:     []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"},
			ID:          "urn:ietf:params:scim:schemas:core:2.0:User",
			Name:        "User",
			Description: "User Account",
			Attributes: []schemasResponseResourceAttribute{
				{
					Name:        "userName",
					Type:        "string",
					MultiValued: false,
					Description: "Unique identifier for the User",
					Required:    true,
					CaseExact:   false,
					Mutability:  "readWrite",
					Returned:    "default",
					Uniqueness:  "server",
				},
				{
					Name:        "name",
					Type:        "complex",
					MultiValued: false,
					Description: "The components of the user's real name.",
					Mutability:  "readWrite",
					Returned:    "default",
					SubAttributes: []schemasResponseResourceAttribute{
						{
							Name:        "formatted",
							Type:        "string",
							Description: "The full name, including all middle names, titles, and suffixes as appropriate, formatted for display.",
							Mutability:  "readWrite",
						},
						{
							Name:        "familyName",
							Type:        "string",
							Description: "The family name of the User, or last name in most Western languages.",
							Mutability:  "readWrite",
						},
						{
							Name:        "givenName",
							Type:        "string",
							Description: "The given name of the User, or first name in most Western languages.",
							Mutability:  "readWrite",
						},
					},
				},
				{
					Name:        "displayName",
					Type:        "string",
					MultiValued: false,
					Description: "The name of the User, suitable for display to end-users.",
					Mutability:  "readWrite",
					Returned:    "default",
				},
				{
					Name:        "profileUrl",
					Type:        "reference",
					MultiValued: false,
					Description: "A fully qualified URL pointing to a page representing the User's online profile.",
					Mutability:  "readWrite",
					Returned:    "default",
				},
				{
					Name:        "locale",
					Type:        "string",
					MultiValued: false,
					Description: "Used to indicate the User's default location for purposes of localizing items such as currency, date time format, or numerical representations.",
					Mutability:  "readWrite",
					Returned:    "default",
				},
				{
					Name:        "active",
					Type:        "boolean",
					MultiValued: false,
					Description: "A Boolean value indicating the User's administrative status.",
					Mutability:  "readWrite",
					Returned:    "default",
				},
				{
					Name:        "password",
					Type:        "string",
					MultiValued: false,
					Description: "The User's cleartext password.",
					Mutability:  "writeOnly",
					Returned:    "never",
				},
				{
					Name:        "emails",
					Type:        "complex",
					MultiValued: true,
					Description: "Email addresses for the user.",
					Mutability:  "readWrite",
					Returned:    "default",
					SubAttributes: []schemasResponseResourceAttribute{
						{
							Name:        "value",
							Type:        "string",
							Description: "Email addresses for the user.",
							Mutability:  "readWrite",
						},
						{
							Name:        "display",
							Type:        "string",
							Description: "A human-readable name, primarily used for display purposes.",
							Mutability:  "readWrite",
						},
						{
							Name:        "type",
							Type:        "string",
							Description: "A label indicating the attribute's function, e.g., 'work' or 'home'.",
							Mutability:  "readWrite",
						},
						{
							Name:        "primary",
							Type:        "boolean",
							Description: "A boolean value indicating the 'primary' or preferred attribute value for this attribute.",
							Mutability:  "readWrite",
						},
					},
				},
				{
					Name:        "photos",
					Type:        "complex",
					MultiValued: true,
					Description: "URLs of photos of the User.",
					Mutability:  "readWrite",
					Returned:    "default",
					SubAttributes: []schemasResponseResourceAttribute{
						{
							Name:        "value",
							Type:        "reference",
							Description: "URL of a photo of the User.",
							Mutability:  "readWrite",
						},
						{
							Name:        "type",
							Type:        "string",
							Description: "A label indicating the attribute's function, i.e., 'photo' or 'thumbnail'.",
							Mutability:  "readWrite",
						},
						{
							Name:        "primary",
							Type:        "boolean",
							Description: "A boolean value indicating the 'primary' or preferred attribute value for this attribute.",
							Mutability:  "readWrite",
						},
					},
				},
			},
			Meta: schemasResponseResourceAttributeMeta{
				ResourceType: "Schema",
				Location:     "/v2/Schemas/urn:ietf:params:scim:schemas:core:2.0:User",
			},
		},
		{
			Schemas:     []string{"urn:ietf:params:scim:schemas:core:2.0:Schema"},
			ID:          "urn:ietf:params:scim:schemas:core:2.0:Group",
			Name:        "Group",
			Description: "Group",
			Attributes: []schemasResponseResourceAttribute{
				{
					Name:        "displayName",
					Type:        "string",
					MultiValued: false,
					Description: "A human-readable name for the Group.",
					Required:    false,
					CaseExact:   false,
					Returned:    "default",
					Uniqueness:  "none",
					Mutability:  "readWrite",
				},
				{
					Name:        "members",
					Type:        "complex",
					MultiValued: true,
					Description: "A list of members of the Group.",
					SubAttributes: []schemasResponseResourceAttribute{
						{
							Name:        "value",
							Type:        "string",
							Description: "Identifier of the member of this Group.",
							Mutability:  "immutable",
							Returned:    "default",
						},
						{
							Name:        "$ref",
							Type:        "reference",
							Description: "The URI of the corresponding Resource.",
							Mutability:  "readOnly",
							Returned:    "default",
						},
						{
							Name:        "display",
							Type:        "string",
							Description: "A human-readable name for the member.",
							Mutability:  "readOnly",
							Returned:    "default",
						},
						{
							Name:        "type",
							Type:        "string",
							Description: "The type of Resource (e.g., 'User' or 'Group').",
							Mutability:  "immutable",
							Returned:    "default",
						},
					},
				},
			},
			Meta: schemasResponseResourceAttributeMeta{
				ResourceType: "Schema",
				Location:     "/v2/Schemas/urn:ietf:params:scim:schemas:core:2.0:Group",
			},
		},
	}

	resp := &schemasResponse{
		Schemas:      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		ItemsPerPage: 50,
		StartIndex:   1,
		TotalResults: len(resources),
		Resources:    resources,
	}

	respBytes, err := json.Marshal(resp)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Write(respBytes)
}

func (s *server) handleResourceTypes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/scim+json")

	res := &responseResourceTypes{
		ItemsPerPage: 2,
		TotalResults: 2,
		StartIndex:   1,
		Schemas:      []string{"urn:ietf:params:scim:api:messages:2.0:ListResponse"},
		Resources: []responseResourceTypesResource{
			{
				resourceCommon: resourceCommon{
					Schemas: []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"},
					ID:      "User",
				},
				Name:        "User",
				Endpoint:    "/Users",
				Description: "User Account",
				Schema:      "urn:ietf:params:scim:schemas:core:2.0:User",
			},
			{
				resourceCommon: resourceCommon{
					Schemas: []string{"urn:ietf:params:scim:schemas:core:2.0:ResourceType"},
					ID:      "Group",
				},
				Name:        "Group",
				Endpoint:    "/Groups",
				Description: "Group",
				Schema:      "urn:ietf:params:scim:schemas:core:2.0:Group",
			},
		},
	}

	respBytes, err := json.Marshal(res)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.Write(respBytes)
}

const (
	scimTypeInvalidFilter = "invalidFilter"
	scimTypeInvalidSyntax = "invalidSyntax"
	scimTypeInvalidValue  = "invalidValue"
	scimTypeUniqueness    = "uniqueness"
)

func (s *server) setError(w http.ResponseWriter, status int, detail string) {
	s.setErrorWithType(w, status, "", detail)
}

func (s *server) setErrorWithType(w http.ResponseWriter, status int, scimType, detail string) {
	resp := &responseError{
		Schemas:  []string{"urn:ietf:params:scim:api:messages:2.0:Error"},
		Status:   fmt.Sprintf("%d", status),
		ScimType: scimType,
		Detail:   detail,
	}
	respBytes, err := json.Marshal(resp)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(status)
	w.Write(respBytes)
}

func (s *server) setErrorAlreadyExists(w http.ResponseWriter, err error) {
	zap.L().Debug("already exists request", zap.Error(err))
	s.setErrorWithType(w, http.StatusConflict, scimTypeUniqueness, "Resource already exists")
}

func (s *server) setErrorInternal(w http.ResponseWriter, err error) {
	zap.L().Debug("returning internal error", zap.Error(err))
	s.setError(w, http.StatusInternalServerError, "Internal error")
}

func (s *server) setErrorBadRequestWithErr(w http.ResponseWriter, scimType string, err error) {
	zap.L().Debug("returning bad request", zap.Error(err))
	s.setErrorWithType(w, http.StatusBadRequest, scimType, err.Error())
}

func (s *server) setErrorInvalidBody(w http.ResponseWriter, err error) {
	zap.L().Debug("returning invalid body", zap.Error(err))
	var maxBytesErr *http.MaxBytesError
	if errors.As(err, &maxBytesErr) {
		s.setError(w, http.StatusRequestEntityTooLarge, "Request body is too large")
		return
	}
	s.setErrorWithType(w, http.StatusBadRequest, scimTypeInvalidSyntax, "Invalid request body")
}

func (s *server) setErrorNotFound(w http.ResponseWriter, err error) {
	zap.L().Debug("returning not found", zap.Error(err))
	s.setError(w, http.StatusNotFound, "Resource not found")
}

func (s *server) setErrorUnavailable(w http.ResponseWriter, err error) {
	zap.L().Debug("returning service unavailable", zap.Error(err))
	s.setError(w, http.StatusServiceUnavailable, "Temporarily unavailable")
}

func (s *server) setErrorFromAPI(w http.ResponseWriter, err error) {
	switch {
	case grpcerr.IsNotFound(err):
		s.setErrorNotFound(w, err)
	case grpcerr.IsInvalidArg(err):
		zap.L().Debug("returning bad request", zap.Error(err))
		s.setError(w, http.StatusBadRequest, "A value is invalid or already in use")
	case grpcerr.IsCanceled(err), grpcerr.IsDeadlineExceeded(err):
		s.setErrorUnavailable(w, err)
	case grpcerr.IsUnauthorized(err), grpcerr.IsPermissionDenied(err),
		grpcerr.IsUnauthenticated(err):
		zap.L().Debug("returning forbidden", zap.Error(err))
		s.setError(w, http.StatusForbidden, "Not allowed")
	default:
		s.setErrorInternal(w, err)
	}
}

func Run(ctx context.Context) error {
	if err := commoninit.Run(ctx, nil); err != nil {
		return err
	}

	octeliumC, err := octeliumc.NewClient(ctx, nil)
	if err != nil {
		return err
	}

	s, err := newServer(ctx, octeliumC)
	if err != nil {
		return err
	}

	if err := s.run(ctx); err != nil {
		return err
	}

	ctl := dpctl.NewController(octeliumC, s)

	watcher := watchers.NewEnterpriseV1(octeliumC)
	if err := watcher.DirectoryProvider(ctx, nil, ctl.OnAdd, ctl.OnUpdate, ctl.OnDelete); err != nil {
		return err
	}

	dpwatcher.New(octeliumC).Run(ctx)

	healthcheck.Run(vutils.HealthCheckPortManagedService)
	zap.L().Info("SCIM server is now running...")

	<-ctx.Done()

	return nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reqCtx := middlewares.GetCtxRequestContext(r.Context())
	dp := reqCtx.DirectoryProvider
	if reqCtx.DirectoryProvider == nil || reqCtx.Session == nil {
		zap.L().Warn("Could not find reqCtx info. This should not happen in production")
		s.setError(w, 404, "")
		return
	}

	zap.L().Debug("New SCIM req", zap.String("path", r.RequestURI), zap.String("method", r.Method))

	switch {
	case strings.HasPrefix(r.URL.Path, s.getUserPrefix(dp)):
		s.serveUser(w, r, dp)
		return
	case strings.HasPrefix(r.URL.Path, s.getGroupPrefix(dp)):
		s.serveGroup(w, r, dp)
		return
	case r.URL.Path == fmt.Sprintf("%s/ServiceProviderConfig", s.getPrefix(dp)) && r.Method == http.MethodGet:
		s.handleServiceProviderConfig(w, r)
		return
	case r.URL.Path == fmt.Sprintf("%s/ResourceTypes", s.getPrefix(dp)) && r.Method == http.MethodGet:
		s.handleResourceTypes(w, r)
		return
	case r.URL.Path == fmt.Sprintf("%s/Schemas", s.getPrefix(dp)) && r.Method == http.MethodGet:
		s.handleSchemas(w, r)
		return
	default:
		zap.L().Debug("Invalid path", zap.String("path", r.URL.Path))
		s.setError(w, 404, "")
		return
	}
}

func (s *server) serveUser(w http.ResponseWriter, r *http.Request, dp *enterprisev1.DirectoryProvider) {

	suffix := strings.TrimPrefix(r.URL.Path, s.getUserPrefix(dp))

	if suffix == "" {
		switch {
		case r.Method == "GET":
			s.handleListUser(w, r)
			return
		case r.Method == "POST":
			s.serveChange(w, r, metricsee.DirectoryChangeCreate, s.handleCreateUser)
			return
		default:
			s.setError(w, 404, "")
			return
		}
	}

	switch {
	case r.Method == "GET":
		s.handleGetUser(w, r)
		return
	case r.Method == "PUT":
		s.handleUpdateUser(w, r)
		return
	case r.Method == "PATCH":
		s.handlePatchUser(w, r)
		return
	case r.Method == "DELETE":
		s.serveChange(w, r, metricsee.DirectoryChangeDelete, s.handleDeleteUser)
		return
	}

	s.setError(w, 404, "")
}

func (s *server) serveGroup(w http.ResponseWriter, r *http.Request, dp *enterprisev1.DirectoryProvider) {

	suffix := strings.TrimPrefix(r.URL.Path, s.getGroupPrefix(dp))

	if suffix == "" {
		switch {
		case r.Method == "GET":
			s.handleListGroup(w, r)
			return
		case r.Method == "POST":
			s.serveChange(w, r, metricsee.DirectoryChangeCreate, s.handleCreateGroup)
			return
		default:
			s.setError(w, 404, "")
			return
		}
	}

	switch {
	case r.Method == "GET":
		s.handleGetGroup(w, r)
		return
	case r.Method == "PUT":
		s.handleUpdateGroup(w, r)
		return
	case r.Method == "PATCH":
		s.handlePatchGroup(w, r)
		return
	case r.Method == "DELETE":
		s.serveChange(w, r, metricsee.DirectoryChangeDelete, s.handleDeleteGroup)
		return
	}

	s.setError(w, 404, "")
}

func (s *server) getHTTPHandler(ctx context.Context) (http.Handler, error) {
	chain := httputils.New()

	chain = chain.Append(func(next http.Handler) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx := context.WithValue(r.Context(), middlewares.CtxRequestContext, &middlewares.RequestContext{})
			next.ServeHTTP(w, r.WithContext(ctx))
		}), nil
	})

	chain = chain.Append(func(next http.Handler) (http.Handler, error) {
		return auth.New(ctx, next, s.octeliumC)
	})

	handler, err := chain.Then(s)
	if err != nil {
		return nil, err
	}

	handler = http.AllowQuerySemicolons(withSCIMRejections(handler))

	return handler, nil
}

func (s *server) getPrefix(dp *enterprisev1.DirectoryProvider) string {
	return fmt.Sprintf("%s/%s", prefixScim, dp.Status.Id)
}

func (s *server) getUserPrefix(dp *enterprisev1.DirectoryProvider) string {
	return fmt.Sprintf("%s%s", s.getPrefix(dp), prefixUser)
}

func (s *server) getGroupPrefix(dp *enterprisev1.DirectoryProvider) string {
	return fmt.Sprintf("%s%s", s.getPrefix(dp), prefixGroup)
}

const prefixScim = "/scim"
const prefixUser = "/Users"
const prefixGroup = "/Groups"

func (s *server) doSynchronize(ctx context.Context, dp *enterprisev1.DirectoryProvider) error {
	switch dp.Spec.Type.(type) {
	case *enterprisev1.DirectoryProvider_Spec_GoogleWorkspace_:
		p, err := googleworkspace.NewProvider(ctx, s.octeliumC, dp)
		if err != nil {
			return err
		}
		return p.Synchronize(ctx)
	case *enterprisev1.DirectoryProvider_Spec_Keycloak_:
		p, err := keycloak.NewProvider(ctx, s.octeliumC, dp)
		if err != nil {
			return err
		}
		return p.Synchronize(ctx)
	}
	return nil
}

func (s *server) Synchronize(ctx context.Context, dp *enterprisev1.DirectoryProvider) error {
	if err := s.markSyncStarted(ctx, dp.Metadata.Uid); err != nil {
		metricutils.AddSync(ctx, err)
		return err
	}

	syncCtx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	syncErr := s.doSynchronize(syncCtx, dp)
	metricutils.AddSync(ctx, syncErr)

	if err := s.markSyncFinished(ctx, dp.Metadata.Uid, syncErr); err != nil {
		zap.L().Warn("Could not record directoryProvider sync result",
			zap.String("directoryProvider", dp.Metadata.Name), zap.Error(err))
	}

	return syncErr
}

func (s *server) markSyncStarted(ctx context.Context, dpUID string) error {
	cur, err := s.octeliumC.EnterpriseC().GetDirectoryProvider(ctx, &rmetav1.GetOptions{Uid: dpUID})
	if err != nil {
		return err
	}
	if cur.Status == nil {
		cur.Status = &enterprisev1.DirectoryProvider_Status{}
	}
	cur.Status.Synchronization = &enterprisev1.DirectoryProvider_Status_Synchronization{
		State:     enterprisev1.DirectoryProvider_Status_Synchronization_SYNCING,
		CreatedAt: pbutils.Now(),
	}
	_, err = s.octeliumC.EnterpriseC().UpdateDirectoryProvider(ctx, cur)
	return err
}

func (s *server) markSyncFinished(ctx context.Context, dpUID string, syncErr error) error {
	cur, err := s.octeliumC.EnterpriseC().GetDirectoryProvider(ctx, &rmetav1.GetOptions{Uid: dpUID})
	if err != nil {
		return err
	}

	sync := cur.Status.Synchronization
	if sync == nil {
		sync = &enterprisev1.DirectoryProvider_Status_Synchronization{}
		cur.Status.Synchronization = sync
	}

	sync.State = enterprisev1.DirectoryProvider_Status_Synchronization_SUCCESS
	if syncErr != nil {
		sync.State = enterprisev1.DirectoryProvider_Status_Synchronization_FAILED
	}
	sync.CompletedAt = timestamppb.Now()

	cur.Status.LastSynchronizations = appendLastSync(cur.Status.LastSynchronizations, sync)

	_, err = s.octeliumC.EnterpriseC().UpdateDirectoryProvider(ctx, cur)
	return err
}

const maxLastSynchronizations = 100

func appendLastSync(
	history []*enterprisev1.DirectoryProvider_Status_Synchronization,
	rec *enterprisev1.DirectoryProvider_Status_Synchronization,
) []*enterprisev1.DirectoryProvider_Status_Synchronization {
	entry := &enterprisev1.DirectoryProvider_Status_Synchronization{
		State:       rec.State,
		CreatedAt:   rec.CreatedAt,
		CompletedAt: rec.CompletedAt,
	}
	history = append([]*enterprisev1.DirectoryProvider_Status_Synchronization{entry}, history...)
	if len(history) > maxLastSynchronizations {
		history = history[:maxLastSynchronizations]
	}
	return history
}

func getItemsPerPage(r *http.Request) uint32 {
	raw := r.URL.Query().Get("count")
	if raw == "" {
		return maxItemsPerPage
	}

	val, err := strconv.Atoi(raw)
	if err != nil {
		return maxItemsPerPage
	}
	if val < 0 || val > maxItemsPerPage {
		return maxItemsPerPage
	}

	return uint32(val)
}

const maxStartIndex = 100000

func getSCIMCount(r *http.Request) uint32 {
	raw := r.URL.Query().Get("count")
	if raw == "" {
		return maxItemsPerPage
	}

	val, err := strconv.Atoi(raw)
	if err != nil {
		return maxItemsPerPage
	}

	if val < 0 {
		return maxItemsPerPage
	}

	if val > maxItemsPerPage {
		return maxItemsPerPage
	}

	return uint32(val)
}

func getSCIMStartIndex(r *http.Request) uint32 {
	raw := r.URL.Query().Get("startIndex")
	if raw == "" {
		return 1
	}

	val, err := strconv.Atoi(raw)
	if err != nil {
		return 1
	}

	if val < 1 || val > maxStartIndex {
		return 1
	}

	return uint32(val)
}

func getBackendPage(r *http.Request) uint32 {
	count := getSCIMCount(r)
	if count == 0 {
		return 0
	}

	startIndex := getSCIMStartIndex(r)
	return (startIndex - 1) / count
}
