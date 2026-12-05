package aws

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strings"

	"github.com/slashdevops/idp-scim-sync/internal/secret"
)

// AWS SSO SCIM API
// reference: https://docs.aws.amazon.com/singlesignon/latest/developerguide/what-is-scim.html

// Resource paths of the AWS SSO SCIM API, appended to the tenant endpoint.
const (
	// UsersPath is the path of the Users resource collection.
	UsersPath = "/Users"

	// GroupsPath is the path of the Groups resource collection.
	GroupsPath = "/Groups"

	// ServiceProviderConfigPath is the path of the service provider
	// configuration resource.
	ServiceProviderConfigPath = "/ServiceProviderConfig"
)

// Content types used by the AWS SSO SCIM API.
const (
	// ContentTypeSCIMJSON is the media type sent on request bodies, per
	// RFC 7644 section 3.1.
	ContentTypeSCIMJSON = "application/scim+json"

	// ContentTypeJSON is the media type this client accepts in responses.
	ContentTypeJSON = "application/json"
)

var (
	// ErrURLEmpty is returned when the URL is empty.
	ErrURLEmpty = errors.New("aws: url may not be empty")

	// ErrCreateGroupRequestEmpty is returned when the create group request is empty.
	ErrCreateGroupRequestEmpty = errors.New("aws: create group request may not be empty")

	// ErrCreateUserRequestEmpty is returned when the create user request is empty.
	ErrCreateUserRequestEmpty = errors.New("aws: create user request may not be empty")

	// ErrPatchGroupRequestEmpty is returned when the patch group request is empty.
	ErrPatchGroupRequestEmpty = errors.New("aws: patch group request may not be empty")

	// ErrGroupIDEmpty is returned when the group id is empty.
	ErrGroupIDEmpty = errors.New("aws: group id may not be empty")

	// ErrPatchUserRequestEmpty is returned when the patch user request is empty.
	ErrPatchUserRequestEmpty = errors.New("aws: patch user request may not be empty")

	// ErrPutUserRequestEmpty is returned when the put user request is empty.
	ErrPutUserRequestEmpty = errors.New("aws: put user request may not be empty")

	// ErrUserExternalIDEmpty is returned when the user externalId is empty.
	ErrUserExternalIDEmpty = errors.New("aws: externalId may not be empty")

	// ErrGroupDisplayNameEmpty is returned when the userName is empty.
	ErrGroupDisplayNameEmpty = errors.New("aws: displayName may not be empty")

	// ErrGroupExternalIDEmpty is returned when the userName is empty.
	ErrGroupExternalIDEmpty = errors.New("aws: externalId may not be empty")

	// ErrBearerTokenEmpty is returned when the bearer token is empty.
	ErrBearerTokenEmpty = errors.New("aws: bearer token may not be empty")

	// ErrServiceProviderConfigEmpty is returned when the service provider config is empty.
	ErrServiceProviderConfigEmpty = errors.New("aws: service provider config may not be empty")

	// ErrConflictUnresolved is returned when the AWS SCIM API keeps answering
	// 409 Conflict but the follow-up lookup finds nothing, even after the single
	// permitted retry with externalId cleared.
	ErrConflictUnresolved = errors.New("aws: conflict could not be resolved after retrying without externalId")
)

//go:generate go tool mockgen -package=mocks -destination=../../mocks/aws/scim_mocks.go -source=scim.go HTTPClient

// HTTPClient is an interface for sending HTTP requests.
type HTTPClient interface {
	Do(req *http.Request) (*http.Response, error)
}

// SCIMService is an AWS SCIM Service.
type SCIMService struct {
	httpClient HTTPClient
	url        *url.URL

	// authorization is the complete Authorization header value, built once
	// rather than on every request. As a secret.String it cannot be printed.
	authorization secret.String
	UserAgent     string
}

// NewSCIMService creates a new AWS SCIM Service.
func NewSCIMService(httpClient HTTPClient, urlStr, token string) (*SCIMService, error) {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}

	if urlStr == "" {
		return nil, ErrURLEmpty
	}

	u, err := url.Parse(urlStr)
	if err != nil {
		return nil, fmt.Errorf("aws: error parsing url: %w", err)
	}

	if token == "" {
		return nil, ErrBearerTokenEmpty
	}

	// Register the token, so no secret.Writer lets it through even when a
	// caller logs it in some other form.
	secret.Register(token)

	return &SCIMService{
		httpClient:    httpClient,
		url:           u,
		authorization: secret.New("Bearer " + token),
	}, nil
}

// newRequest creates an http.Request with the given method, URL, and (optionally) body.
func (s *SCIMService) newRequest(ctx context.Context, method string, u *url.URL, body any) (*http.Request, error) {
	var buf io.ReadWriter
	if body != nil {
		buf = &bytes.Buffer{}
		enc := json.NewEncoder(buf)
		enc.SetEscapeHTML(false)

		err := enc.Encode(body)
		if err != nil {
			return nil, fmt.Errorf("aws: error encoding request body: %w", err)
		}
	}

	req, err := http.NewRequestWithContext(ctx, method, u.String(), buf)
	if err != nil {
		return nil, fmt.Errorf("aws: error creating request: %w", err)
	}

	if body != nil {
		req.Header.Set("Content-Type", ContentTypeSCIMJSON)
	}

	req.Header.Set("Accept", ContentTypeJSON)

	if s.UserAgent != "" {
		req.Header.Set("User-Agent", s.UserAgent)
	}

	return req, nil
}

// do sends an HTTP request and returns an HTTP response, following policy (e.g. redirects, cookies, auth) as configured on the client.
func (s *SCIMService) do(ctx context.Context, req *http.Request) (*http.Response, error) {
	// Check if context is already cancelled
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Set bearer token
	req.Header.Set("Authorization", s.authorization.Reveal())

	resp, err := s.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("aws do: error sending request: %w", err)
	}

	return resp, nil
}

// checkHTTPResponse checks the status code of the HTTP response.
func (s *SCIMService) checkHTTPResponse(resp *http.Response) error {
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusBadRequest {
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return fmt.Errorf("aws checkHTTPResponse: error reading response body: %w", err)
		}

		// Try to parse structured error response
		var errorResp struct {
			Schemas  []string `json:"schemas"`
			ScimType string   `json:"scimType"`
			Detail   string   `json:"detail"`
			Status   string   `json:"status"`
		}

		if json.Unmarshal(body, &errorResp) == nil && errorResp.Detail != "" {
			return &HTTPResponseError{StatusCode: resp.StatusCode, Code: errorResp.ScimType, Message: errorResp.Detail}
		}

		slog.Debug("aws checkHTTPResponse()", "statusCode", resp.StatusCode, "status", resp.Status, "body", string(body))

		return &HTTPResponseError{StatusCode: resp.StatusCode, Code: resp.Status, Message: string(body)}
	}

	return nil
}

// CreateUser creates a new user in the AWS SSO Using the API.
// references:
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/createuser.html
func (s *SCIMService) CreateUser(ctx context.Context, cur *CreateUserRequest) (*CreateUserResponse, error) {
	if cur == nil {
		return nil, ErrCreateUserRequestEmpty
	}
	if err := cur.Validate(); err != nil {
		return nil, fmt.Errorf("aws CreateUser: error validating user: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath)

	req, err := s.newRequest(ctx, http.MethodPost, reqURL, *cur)
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error creating request, user: %s, http method: %s, url: %v, error: %w", cur.UserName, http.MethodPost, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error sending request, user: %s, http method: %s, url: %v, error: %w", cur.UserName, http.MethodPost, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response CreateUserResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws CreateUser: user: %s, error decoding response body: %w", cur.UserName, err)
	}

	return &response, nil
}

// CreateOrGetUser creates a new user or get the user information in the AWS SSO Using the API.
// This function will try to create a new user but if received a 409 http error (ConflictException	User already exists.)
// execute a request to get the user information and return it.
//
// NOTE: this function is created to avoid the existing problem with the limitation of the
// AWS SCIM API about retrieve a maximum of 50 users at a time.
//
// references:
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/createuser.html
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/getuser.html
func (s *SCIMService) CreateOrGetUser(ctx context.Context, cur *CreateUserRequest) (*CreateUserResponse, error) {
	return s.createOrGetUser(ctx, cur, false)
}

// createOrGetUser carries out CreateOrGetUser, with retried recording whether
// the externalId-cleared retry has already been spent. The retry is permitted
// exactly once: without a limit, an AWS SCIM endpoint that keeps answering 409
// while the follow-up lookup keeps returning nothing would recurse until the
// goroutine stack was exhausted.
func (s *SCIMService) createOrGetUser(ctx context.Context, cur *CreateUserRequest, retried bool) (*CreateUserResponse, error) {
	if cur == nil {
		return nil, ErrCreateUserRequestEmpty
	}
	if err := cur.Validate(); err != nil {
		return nil, fmt.Errorf("aws CreateOrGetUser: error validating user: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath)

	req, err := s.newRequest(ctx, http.MethodPost, reqURL, *cur)
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error creating request, user: %s, http method: %s, url: %v, error: %w", cur.UserName, http.MethodPost, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws CreateUser: error sending request, user: %s, http method: %s, url: %v, error: %w", cur.UserName, http.MethodPost, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		// http.StatusConflict is 409
		if httpErr, ok := errors.AsType[*HTTPResponseError](e); ok && httpErr.StatusCode == http.StatusConflict {
			slog.Warn(
				"aws CreateOrGetUser: user already exists with same name or externalId, trying to get the user information",
				"user", cur.UserName,
				"name", cur.DisplayName,
				"id", cur.ID,
			)

			response, err := s.GetUserByUserName(ctx, cur.UserName)
			if err != nil {
				return nil, fmt.Errorf("aws CreateOrGetUser: error getting user information: %w", err)
			}

			slog.Debug("aws CreateOrGetUser: obtained user information",
				"user", cur.UserName,
				"id", response.ID,
				"externalId", response.ExternalID,
				"active", response.Active,
				"displayName", response.DisplayName,
			)

			// Check if the user already exists, same externalId but different email, email change in the identity provider
			// when response.ID is empty, the user does not exists, so this is the case when the new user is a existing user
			// with a different email same externalId.
			if response.ID == "" {
				if retried {
					slog.Error("aws CreateOrGetUser: user still conflicts after retrying without ExternalID, giving up",
						"user", cur.UserName,
						"name", cur.DisplayName,
					)
					return nil, fmt.Errorf("aws CreateOrGetUser: user: %s: %w", cur.UserName, ErrConflictUnresolved)
				}

				slog.Warn("aws CreateOrGetUser: user already exists, but with a different name, same id",
					"user", cur.UserName,
					"name", cur.DisplayName,
				)

				// remove the ExternalID from the user request, and retry once to create the new user
				slog.Warn("aws CreateOrGetUser: removing ExternalID from the user request, retrying once to create the new user",
					"user", cur.UserName,
					"name", cur.DisplayName,
				)

				cur.ExternalID = ""
				return s.createOrGetUser(ctx, cur, true)
			}

			curesp := CreateUserResponse(*(*User)(response))

			// check if the user attributes are the same
			// maybe the user in the SCIM side was changed, so we need to update the user in the SCIM Side
			// according to the create user request
			existingUser := (*User)(response)
			requestedUser := (*User)(cur)
			if !usersEqual(requestedUser, existingUser) {
				slog.Warn("aws CreateOrGetUser: user already exists, but attributes are different, updating the user",
					"user", response.UserName,
					"id", response.ID,
					"externalId", response.ExternalID,
					"active", response.Active,
					"displayName", response.DisplayName,
					"email", existingUser.GetPrimaryEmailAddress(),
				)

				pur := PutUserRequest(*requestedUser)
				pur.ID = response.ID

				resp, err := s.PutUser(ctx, &pur)
				if err != nil {
					return nil, fmt.Errorf("aws CreateOrGetUser: error updating user: %w", err)
				}

				curesp = CreateUserResponse(*(*User)(resp))
			}

			return &curesp, nil
		}
		return nil, e
	}

	var response CreateUserResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws CreateOrGetUser: user: %s, error decoding response body: %w", cur.UserName, err)
	}

	return &response, nil
}

// usersEqual compares two users by their sync-relevant attributes,
// ignoring server-assigned fields (ID, Meta, Schemas).
func usersEqual(a, b *User) bool {
	if a.UserName != b.UserName || a.DisplayName != b.DisplayName || a.Active != b.Active {
		return false
	}
	if a.ExternalID != b.ExternalID || a.Title != b.Title || a.UserType != b.UserType {
		return false
	}
	if a.PreferredLanguage != b.PreferredLanguage || a.NickName != b.NickName {
		return false
	}
	if a.ProfileURL != b.ProfileURL || a.Locale != b.Locale || a.Timezone != b.Timezone {
		return false
	}
	if (a.Name == nil) != (b.Name == nil) {
		return false
	}
	if a.Name != nil && (a.Name.GivenName != b.Name.GivenName || a.Name.FamilyName != b.Name.FamilyName || a.Name.Formatted != b.Name.Formatted || a.Name.MiddleName != b.Name.MiddleName) {
		return false
	}
	if len(a.Emails) != len(b.Emails) {
		return false
	}
	for i := range a.Emails {
		if a.Emails[i] != b.Emails[i] {
			return false
		}
	}
	return true
}

// DeleteUser deletes a user in the AWS SSO Using the API.
func (s *SCIMService) DeleteUser(ctx context.Context, id string) error {
	if id == "" {
		return ErrUserIDEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return fmt.Errorf("aws: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath, id)

	req, err := s.newRequest(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return fmt.Errorf("aws: error creating request, http method: %s, url: %v, error: %w", http.MethodDelete, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return fmt.Errorf("aws: error sending request, http method: %s, url: %v, error: %w", http.MethodDelete, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		// http.StatusNotFound is 404
		// in this case, the user was already deleted manually, so we can ignore the error
		if httpErr, ok := errors.AsType[*HTTPResponseError](e); ok && httpErr.StatusCode == http.StatusNotFound {
			slog.Warn("aws DeleteUser: user id does not exist, maybe it was already deleted because the username changed", "id", id)
			return nil
		}
		return e
	}
	return nil
}

// GetUserByUserName gets a user by username in the AWS SSO Using the API.
func (s *SCIMService) GetUserByUserName(ctx context.Context, userName string) (*GetUserResponse, error) {
	if userName == "" {
		return nil, ErrUserUserNameEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws GetUserByUserName: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath)

	filter := fmt.Sprintf("userName eq %q", userName)
	q := reqURL.Query()
	q.Add("filter", filter)
	reqURL.RawQuery = q.Encode()

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws GetUserByUserName: error creating request, userName: %s, http method: %s, url: %v, error: %w", userName, http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws GetUserByUserName: error sending request, userName: %s, http method: %s, url: %v, error: %w", userName, http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var lur ListUsersResponse
	if err = json.NewDecoder(resp.Body).Decode(&lur); err != nil {
		return nil, fmt.Errorf("aws GetUserByUserName: userName: %s, error decoding response body: %w", userName, err)
	}

	if len(lur.Resources) > 0 {
		response := GetUserResponse(*lur.Resources[0])
		return &response, nil
	}

	return &GetUserResponse{}, nil
}

// GetUser returns an user from the AWS SSO Using the API
func (s *SCIMService) GetUser(ctx context.Context, userID string) (*GetUserResponse, error) {
	if userID == "" {
		return nil, ErrUserIDEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws GetUser: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath, userID)

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws GetUser: error creating request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws GetUser: error sending request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response GetUserResponse
	if err = json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws GetUser: error decoding response body: %w", err)
	}

	return &response, nil
}

// ListUsers returns a list of users from the AWS SSO Using the API
func (s *SCIMService) ListUsers(ctx context.Context, filter string) (*ListUsersResponse, error) {
	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws ListUsers: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath)

	if filter != "" {
		q := reqURL.Query()
		q.Add("filter", filter)
		reqURL.RawQuery = q.Encode()
	}

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws ListUsers: error creating request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws ListUsers: error sending request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response ListUsersResponse
	if err = json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws ListUsers: error decoding response body: %w", err)
	}

	return &response, nil
}

// PatchUser updates a user in the AWS SSO Using the API
func (s *SCIMService) PatchUser(ctx context.Context, pur *PatchUserRequest) error {
	if pur == nil {
		return ErrPatchUserRequestEmpty
	}
	if err := pur.Validate(); err != nil {
		return fmt.Errorf("aws: error validating user: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return fmt.Errorf("aws: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath, pur.User.ID)

	req, err := s.newRequest(ctx, http.MethodPatch, reqURL, pur.Patch)
	if err != nil {
		return fmt.Errorf("aws: error creating request, http method: %s, url: %v, error: %w", http.MethodPatch, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return fmt.Errorf("aws: error sending request, http method: %s, url: %v, error: %w", http.MethodPatch, reqURL.String(), err)
	}
	defer resp.Body.Close()

	err = s.checkHTTPResponse(resp)
	if err != nil {
		return err
	}

	return nil
}

// PutUser creates a new user in the AWS SSO Using the API.
func (s *SCIMService) PutUser(ctx context.Context, pur *PutUserRequest) (*PutUserResponse, error) {
	if pur == nil {
		return nil, ErrPutUserRequestEmpty
	}
	if err := pur.Validate(); err != nil {
		return nil, fmt.Errorf("aws PutUser: error validating user: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws PutUser: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, UsersPath, pur.ID)

	req, err := s.newRequest(ctx, http.MethodPut, reqURL, *pur)
	if err != nil {
		return nil, fmt.Errorf("aws PutUser: error creating request, http method: %s, url: %v, error: %w", http.MethodPut, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws PutUser: error sending request, http method: %s, url: %v, error: %w", http.MethodPut, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response PutUserResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws PutUser: error decoding response body: %w", err)
	}

	return &response, nil
}

// GetGroupByDisplayName gets a group by display name from AWS SSO Using the API.
func (s *SCIMService) GetGroupByDisplayName(ctx context.Context, displayName string) (*GetGroupResponse, error) {
	if displayName == "" {
		return nil, ErrGroupDisplayNameEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws GetGroupByDisplayName: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath)

	filter := fmt.Sprintf("displayName eq %q", displayName)
	q := reqURL.Query()
	q.Add("filter", filter)
	reqURL.RawQuery = q.Encode()

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws GetGroupByDisplayName: error creating request, displayName: %s, http method: %s, url: %v, error: %w", displayName, http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws GetGroupByDisplayName: error sending request, displayName: %s, http method: %s, url: %v, error: %w", displayName, http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var lgr ListGroupsResponse
	if err = json.NewDecoder(resp.Body).Decode(&lgr); err != nil {
		return nil, fmt.Errorf("aws GetGroupByDisplayName: displayName: %s, error decoding response body: %w", displayName, err)
	}

	if len(lgr.Resources) > 0 {
		response := GetGroupResponse(*lgr.Resources[0])
		return &response, nil
	}

	return &GetGroupResponse{}, nil
}

// ListGroups returns a list of groups from the AWS SSO using the API.
//
// This is a non-paginated call: the response contains TotalResults, ItemsPerPage
// and StartIndex but no NextCursor. The AWS SCIM endpoint caps the result at
// 100 groups per page when no cursor is supplied, so callers that need to walk
// every group should use ListGroupsWithCursor instead.
//
// Reference: https://docs.aws.amazon.com/singlesignon/latest/developerguide/listgroups.html
func (s *SCIMService) ListGroups(ctx context.Context, filter string) (*ListGroupsResponse, error) {
	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws ListGroups: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath)

	if filter != "" {
		q := reqURL.Query()
		q.Add("filter", filter)
		reqURL.RawQuery = q.Encode()
	}

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws ListGroups: error creating request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws ListGroups: error sending request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response ListGroupsResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws ListGroups: error decoding response body: %w", err)
	}

	return &response, nil
}

// ListGroupsPageSize is the maximum number of groups returned per page by the
// AWS IAM Identity Center SCIM ListGroups endpoint. Cursor-based pagination
// uses this limit implicitly when no count is supplied.
//
// Reference: https://docs.aws.amazon.com/singlesignon/latest/developerguide/listgroups.html
const ListGroupsPageSize = 100

// ListGroupsWithCursor returns one page of groups using AWS IAM Identity
// Center SCIM cursor-based pagination.
//
// Pass an empty cursor on the first call: the bare "?cursor" parameter is
// required by AWS to switch the endpoint into cursor mode. For each subsequent
// page, pass the NextCursor returned by the previous response. The response is
// the final page when NextCursor is empty.
//
// The filter argument is forwarded verbatim and, when non-empty, must follow
// the AWS-supported filter combinations (for example: members.value eq "<id>").
//
// Reference: https://docs.aws.amazon.com/singlesignon/latest/developerguide/listgroups.html
func (s *SCIMService) ListGroupsWithCursor(ctx context.Context, filter, cursor string) (*ListGroupsResponse, error) {
	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws ListGroupsWithCursor: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath)

	// AWS requires the "cursor" parameter to be present (even when empty) to
	// switch the endpoint into cursor-paginated mode. url.Values omits empty
	// values, so build the query string manually to preserve the bare "cursor"
	// form for the first page request.
	var parts []string
	if cursor == "" {
		parts = append(parts, "cursor")
	} else {
		parts = append(parts, "cursor="+url.QueryEscape(cursor))
	}
	if filter != "" {
		parts = append(parts, "filter="+url.QueryEscape(filter))
	}
	reqURL.RawQuery = strings.Join(parts, "&")

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws ListGroupsWithCursor: error creating request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws ListGroupsWithCursor: error sending request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response ListGroupsResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws ListGroupsWithCursor: error decoding response body: %w", err)
	}

	return &response, nil
}

// CreateGroup creates a new group in the AWS SSO Using the API
// reference:
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/creategroup.html
func (s *SCIMService) CreateGroup(ctx context.Context, cgr *CreateGroupRequest) (*CreateGroupResponse, error) {
	if cgr == nil {
		return nil, ErrCreateGroupRequestEmpty
	}
	if err := cgr.Validate(); err != nil {
		return nil, fmt.Errorf("aws CreateGroup: error validating group: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws CreateGroup: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath)

	req, err := s.newRequest(ctx, http.MethodPost, reqURL, *cgr)
	if err != nil {
		return nil, fmt.Errorf("aws CreateGroup: error creating request, http method: %s, url: %v, error: %w", http.MethodPost, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws CreateGroup: error sending request, http method: %s, url: %v, error: %w", http.MethodPost, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response CreateGroupResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws CreateGroup: error decoding response body: %w", err)
	}

	return &response, nil
}

// CreateOrGetGroup creates a new group in the AWS SSO Using the API
// This function will try to create a new group but if received a 409 http error (ConflictException	User already exists.)
// execute a request to get the group information and return it.
//
// NOTE: this function is created to avoid the existing problem with the limitation of the
// AWS SCIM API about retrieve a maximum of 50 groups at a time.
//
// references:
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/creategroup.html
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/getgroup.html
func (s *SCIMService) CreateOrGetGroup(ctx context.Context, cgr *CreateGroupRequest) (*CreateGroupResponse, error) {
	return s.createOrGetGroup(ctx, cgr, false)
}

// createOrGetGroup carries out CreateOrGetGroup, with retried recording whether
// the externalId-cleared retry has already been spent. As with createOrGetUser,
// the retry is permitted exactly once so a persistently conflicting endpoint
// cannot drive unbounded recursion.
func (s *SCIMService) createOrGetGroup(ctx context.Context, cgr *CreateGroupRequest, retried bool) (*CreateGroupResponse, error) {
	if cgr == nil {
		return nil, ErrCreateGroupRequestEmpty
	}
	if err := cgr.Validate(); err != nil {
		return nil, fmt.Errorf("aws CreateOrGetGroup: error validating group: %w", err)
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws CreateOrGetGroup: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath)

	req, err := s.newRequest(ctx, http.MethodPost, reqURL, *cgr)
	if err != nil {
		return nil, fmt.Errorf("aws CreateOrGetGroup: error creating request, group: %s, http method: %s, url: %v, error: %w", cgr.DisplayName, http.MethodPost, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws CreateOrGetGroup: error sending request, group: %s, http method: %s, url: %v, error: %w", cgr.DisplayName, http.MethodPost, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		// http.StatusConflict is 409
		if httpErr, ok := errors.AsType[*HTTPResponseError](e); ok && httpErr.StatusCode == http.StatusConflict {
			slog.Warn("aws CreateOrGetGroup: groups already exists with same name or externalId, trying to get the group information", "name", cgr.DisplayName)

			// This is because the group already exists, but exists with the same name
			response, err := s.GetGroupByDisplayName(ctx, cgr.DisplayName)
			if err != nil {
				return nil, fmt.Errorf("aws CreateOrGetGroup: error getting group information: %w", err)
			}

			slog.Warn("aws CreateOrGetGroup: obtained group information", "group", cgr.DisplayName, "id", response.ID)

			// Check if the group already exists, same externalId but different name, name change in the identity provider
			// when response.ID is empty, the group does not exists, so this is the case when the new group is a existing group
			// with a different name same externalId.
			if response.ID == "" {
				if retried {
					slog.Error("aws CreateOrGetGroup: group still conflicts after retrying without ExternalID, giving up", "group", cgr.DisplayName)
					return nil, fmt.Errorf("aws CreateOrGetGroup: group: %s: %w", cgr.DisplayName, ErrConflictUnresolved)
				}

				slog.Warn("aws CreateOrGetGroup: group already exists, but with a different name, same id", "group", cgr.DisplayName)

				// remove the ExternalID from the group request, and retry once to create the new group name
				slog.Warn("aws CreateOrGetGroup: removing ExternalID from the group request, retrying once to create the new group name", "group", cgr.DisplayName)

				cgr.ExternalID = ""
				return s.createOrGetGroup(ctx, cgr, true)
			}

			cgresp := CreateGroupResponse(*(*Group)(response))
			return &cgresp, nil
		}

		return nil, e
	}

	var response CreateGroupResponse
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws CreateOrGetGroup: group: %s, error decoding response body: %w", cgr.DisplayName, err)
	}

	return &response, nil
}

// DeleteGroup deletes a group from the AWS SSO Using the API
func (s *SCIMService) DeleteGroup(ctx context.Context, id string) error {
	if id == "" {
		return ErrGroupIDEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return fmt.Errorf("aws DeleteGroup: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath, id)

	req, err := s.newRequest(ctx, http.MethodDelete, reqURL, nil)
	if err != nil {
		return fmt.Errorf("aws DeleteGroup: error creating request, http method: %s, url: %v, error: %w", http.MethodDelete, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return fmt.Errorf("aws DeleteGroup: error sending request, http method: %s, url: %v, error: %w", http.MethodDelete, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		// http.StatusNotFound is 404
		if httpErr, ok := errors.AsType[*HTTPResponseError](e); ok && httpErr.StatusCode == http.StatusNotFound {
			slog.Warn("aws DeleteGroup: group id does not exists, maybe it was already deleted because the name changed", "id", id)
			return nil
		}
		return e
	}

	return nil
}

// PatchGroup updates a group in the AWS SSO Using the API
func (s *SCIMService) PatchGroup(ctx context.Context, pgr *PatchGroupRequest) error {
	if pgr == nil {
		return ErrPatchGroupRequestEmpty
	}
	if pgr.Group.ID == "" {
		return ErrGroupIDEmpty
	}

	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return fmt.Errorf("aws PatchGroup: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, GroupsPath, pgr.Group.ID)

	req, err := s.newRequest(ctx, http.MethodPatch, reqURL, pgr.Patch)
	if err != nil {
		return fmt.Errorf("aws PatchGroup: error creating request, http method: %s, url: %v, error: %w", http.MethodPatch, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return fmt.Errorf("aws PatchGroup: error sending request, http method: %s, url: %v, error: %w", http.MethodPatch, reqURL.String(), err)
	}
	defer resp.Body.Close()

	err = s.checkHTTPResponse(resp)
	if err != nil {
		return err
	}

	return nil
}

// ServiceProviderConfig returns additional information about the AWS SSO SCIM implementation
// references:
// + https://docs.aws.amazon.com/singlesignon/latest/developerguide/serviceproviderconfig.html
func (s *SCIMService) ServiceProviderConfig(ctx context.Context) (*ServiceProviderConfig, error) {
	reqURL, err := url.Parse(s.url.String())
	if err != nil {
		return nil, fmt.Errorf("aws ServiceProviderConfig: error parsing url: %w", err)
	}

	reqURL.Path = path.Join(reqURL.Path, ServiceProviderConfigPath)

	req, err := s.newRequest(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("aws ServiceProviderConfig: error creating request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}

	resp, err := s.do(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("aws ServiceProviderConfig: error sending request, http method: %s, url: %v, error: %w", http.MethodGet, reqURL.String(), err)
	}
	defer resp.Body.Close()

	if e := s.checkHTTPResponse(resp); e != nil {
		return nil, e
	}

	var response ServiceProviderConfig
	if err := json.NewDecoder(resp.Body).Decode(&response); err != nil {
		return nil, fmt.Errorf("aws ServiceProviderConfig: error decoding response body: %w", err)
	}

	return &response, nil
}
