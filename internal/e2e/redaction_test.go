package e2e

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// runTimeout bounds one execution of a binary. Every scenario fails fast
// against the fakes, so hitting it means the program hung.
const runTimeout = 60 * time.Second

// TestNoCredentialInOutput runs both binaries, in every way they can receive
// credentials, at every log level and format, and fails if any fragment of a
// credential appears in anything the process wrote: stdout, stderr, or the
// error payload a Lambda invocation reports.
//
// Each scenario also proves it is not vacuous: the fakes record that the
// credential was actually presented (the SCIM bearer token in an Authorization
// header, the service-account key as a valid signature on a token request), so
// a scenario cannot pass merely because the credential never got loaded.
//
// The fake SCIM API deliberately echoes the presented token back in its error
// detail, the way a careless or hostile upstream might. Output must stay clean
// even then.
func TestNoCredentialInOutput(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs the binaries")
	}

	key := testKey(t)
	binDir := t.TempDir()
	bins := binaries{
		idpscim:    build(t, binDir, "cmd/idpscim"),
		idpscimcli: build(t, binDir, "cmd/idpscimcli"),
	}

	for _, sc := range scenarios() {
		for _, level := range []string{"debug", "info"} {
			for _, format := range []string{"text", "json"} {
				t.Run(fmt.Sprintf("%s/%s/%s", sc.name, level, format), func(t *testing.T) {
					t.Parallel()

					f := newFake(t, &key.PublicKey)
					creds := newCredentials(t, key, f.URL+"/token")
					f.setSecrets(creds)

					got := sc.exec(t, runInput{
						bins:   bins,
						fake:   f,
						creds:  creds,
						level:  level,
						format: format,
					})

					assertNoCredential(t, "stdout", got.stdout, creds)
					assertNoCredential(t, "stderr", got.stderr, creds)
					assertNoCredential(t, "Lambda error payload", got.lambdaPayload, creds)

					if sc.wantSignedAssertion && !f.sawSignedAssertion(creds.keyID) {
						t.Errorf("the run never presented the service-account key to the token endpoint, so the scenario proves nothing\nstdout:\n%s\nstderr:\n%s",
							mask(got.stdout, creds), mask(got.stderr, creds))
					}

					if sc.wantConfigReport && level == "debug" {
						out := got.stdout + got.stderr
						for _, re := range []*regexp.Regexp{awsTokenSetRE, gwsKeySetRE} {
							if !re.MatchString(out) {
								t.Errorf("the logged configuration does not match %s\nstdout:\n%s", re, mask(got.stdout, creds))
							}
						}
					}

					if sc.wantBearer && !f.sawBearer(creds.token) {
						t.Errorf("the run never presented the SCIM token to the SCIM API, so the scenario proves nothing\nstdout:\n%s\nstderr:\n%s",
							mask(got.stdout, creds), mask(got.stderr, creds))
					}
				})
			}
		}
	}
}

// The configuration report, in the text or the JSON handler's form.
var (
	awsTokenSetRE = regexp.MustCompile(`aws_scim_access_token_set"?[=:]true`)
	gwsKeySetRE   = regexp.MustCompile(`gws_service_account_set"?[=:]true`)
)

// scenario is one way of running a binary with credentials.
type scenario struct {
	exec func(t *testing.T, in runInput) captured
	name string

	// wantSignedAssertion means the run must reach the Google token endpoint
	// with an assertion signed by this run's key.
	wantSignedAssertion bool

	// wantBearer means the run must reach the SCIM API with this run's token.
	wantBearer bool

	// wantConfigReport means that at debug level the run logs the
	// configuration, reporting both credentials as set and neither value.
	wantConfigReport bool
}

func scenarios() []scenario {
	return []scenario{
		{
			name: "idpscim/token-from-flag",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscim, in.env(t),
					append(in.idpscimArgs(t), "--aws-scim-access-token", in.creds.token)...)
			},
			wantSignedAssertion: true,
			wantConfigReport:    true,
		},
		{
			name: "idpscim/token-from-env",
			exec: func(t *testing.T, in runInput) captured {
				env := append(in.env(t), "IDPSCIM_AWS_SCIM_ACCESS_TOKEN="+in.creds.token)
				return runCLI(t, in.bins.idpscim, env, in.idpscimArgs(t)...)
			},
			wantSignedAssertion: true,
			wantConfigReport:    true,
		},
		{
			name: "idpscim/token-from-config-file",
			exec: func(t *testing.T, in runInput) captured {
				configFile := filepath.Join(t.TempDir(), "idpscim.yaml")
				writeFile(t, configFile, "aws_scim_access_token: "+in.creds.token+"\n")

				return runCLI(t, in.bins.idpscim, in.env(t),
					append(in.idpscimArgs(t), "--config-file", configFile)...)
			},
			wantSignedAssertion: true,
			wantConfigReport:    true,
		},
		{
			name: "idpscim/secrets-manager",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscim, in.env(t),
					"--use-secrets-manager",
					"--aws-s3-bucket-name", "fake-bucket",
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
			wantSignedAssertion: true,
			wantConfigReport:    true,
		},
		{
			// An operator mistake: the key's content where its path belongs.
			name: "idpscim/key-content-in-path-flag",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscim, in.env(t),
					"--aws-scim-endpoint", in.fake.URL+"/scim/v2/",
					"--aws-scim-access-token", in.creds.token,
					"--gws-user-email", in.creds.userEmail,
					"--gws-service-account-file", in.creds.serviceAccountJSON,
					"--aws-s3-bucket-name", "fake-bucket",
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
		},
		{
			name: "idpscim/lambda",
			exec: func(t *testing.T, in runInput) captured {
				u, err := url.Parse(in.fake.URL)
				if err != nil {
					t.Fatalf("parse fake URL: %v", err)
				}

				env := append(in.env(t),
					"LAMBDA_TASK_ROOT=/var/task",
					"AWS_LAMBDA_FUNCTION_NAME=idpscim-e2e",
					"AWS_LAMBDA_RUNTIME_API="+u.Host,
					"IDPSCIM_LOG_LEVEL="+in.level,
					"IDPSCIM_LOG_FORMAT="+in.format,
					"IDPSCIM_AWS_S3_BUCKET_NAME=fake-bucket",
				)

				return runLambda(t, in.bins.idpscim, env, in.fake)
			},
			wantSignedAssertion: true,
			wantConfigReport:    true,
		},
		{
			name: "idpscimcli/aws-token-from-flag",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscimcli, in.env(t),
					"aws", "users", "list",
					"--aws-scim-endpoint", in.fake.URL+"/scim/v2/",
					"--aws-scim-access-token", in.creds.token,
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
			wantBearer: true,
		},
		{
			name: "idpscimcli/aws-token-from-env",
			exec: func(t *testing.T, in runInput) captured {
				env := append(in.env(t), "IDPSCIM_AWS_SCIM_ACCESS_TOKEN="+in.creds.token)

				return runCLI(t, in.bins.idpscimcli, env,
					"aws", "users", "list",
					"--aws-scim-endpoint", in.fake.URL+"/scim/v2/",
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
			wantBearer: true,
		},
		{
			name: "idpscimcli/gws-key-file",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscimcli, in.env(t),
					"gws", "users", "list",
					"--gws-service-account-file", in.serviceAccountFile(t),
					"--gws-user-email", in.creds.userEmail,
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
			wantSignedAssertion: true,
		},
		{
			name: "idpscimcli/gws-key-content-in-path-flag",
			exec: func(t *testing.T, in runInput) captured {
				return runCLI(t, in.bins.idpscimcli, in.env(t),
					"gws", "users", "list",
					"--gws-service-account-file", in.creds.serviceAccountJSON,
					"--gws-user-email", in.creds.userEmail,
					"--log-level", in.level,
					"--log-format", in.format,
				)
			},
		},
	}
}

type binaries struct {
	idpscim    string
	idpscimcli string
}

// runInput is everything a scenario needs to run one binary once.
type runInput struct {
	fake   *fake
	bins   binaries
	creds  credentials
	level  string
	format string
}

// env returns a minimal, isolated environment: no variable of the developer's
// or the CI runner's leaks in, HOME is empty, and every AWS call goes to the
// fake.
func (in runInput) env(t *testing.T) []string {
	t.Helper()

	home := t.TempDir()

	return []string{
		"HOME=" + home,
		"PATH=/usr/bin:/bin",
		"AWS_ENDPOINT_URL=" + in.fake.URL,
		"AWS_ACCESS_KEY_ID=fake-access-key-id",
		"AWS_SECRET_ACCESS_KEY=fake-secret-access-key",
		"AWS_REGION=us-east-1",
		"AWS_EC2_METADATA_DISABLED=true",
		"AWS_CONFIG_FILE=" + filepath.Join(home, "aws-config"),
		"AWS_SHARED_CREDENTIALS_FILE=" + filepath.Join(home, "aws-credentials"),
	}
}

// idpscimArgs are the idpscim flags every non-Secrets-Manager CLI scenario
// shares. The token is left to the scenario.
func (in runInput) idpscimArgs(t *testing.T) []string {
	t.Helper()

	return []string{
		"--aws-scim-endpoint", in.fake.URL + "/scim/v2/",
		"--gws-user-email", in.creds.userEmail,
		"--gws-service-account-file", in.serviceAccountFile(t),
		"--aws-s3-bucket-name", "fake-bucket",
		"--log-level", in.level,
		"--log-format", in.format,
	}
}

// serviceAccountFile writes this run's service-account JSON to a file and
// returns its path.
func (in runInput) serviceAccountFile(t *testing.T) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "service-account.json")
	writeFile(t, path, in.creds.serviceAccountJSON)

	return path
}

// captured is everything a run wrote.
type captured struct {
	stdout        string
	stderr        string
	lambdaPayload string
}

// runCLI runs a binary to completion. The runs are expected to fail, because
// the fakes reject every credential, so the exit status is not checked: the
// non-vacuity checks prove each run got far enough.
func runCLI(t *testing.T, bin string, env []string, args ...string) captured {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	cmd.Dir = t.TempDir()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	_ = cmd.Run()

	if ctx.Err() != nil {
		t.Fatalf("%s did not finish within %s", filepath.Base(bin), runTimeout)
	}

	return captured{stdout: stdout.String(), stderr: stderr.String()}
}

// runLambda runs the binary as a Lambda function against the fake Runtime
// API, waits for the single invocation to report its result, then stops it.
func runLambda(t *testing.T, bin string, env []string, f *fake) captured {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), runTimeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, bin)
	cmd.Env = env
	cmd.Dir = t.TempDir()

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("start %s: %v", filepath.Base(bin), err)
	}

	var payload []byte
	select {
	case payload = <-f.lambdaResult:
	case <-ctx.Done():
	}

	// A Lambda runtime never exits on its own: it waits for the next event.
	_ = cmd.Process.Kill()
	_ = cmd.Wait()

	if payload == nil {
		t.Fatalf("the Lambda invocation reported no result within %s\nstdout:\n%s\nstderr:\n%s",
			runTimeout, stdout.String(), stderr.String())
	}

	return captured{stdout: stdout.String(), stderr: stderr.String(), lambdaPayload: string(payload)}
}

// credentials are the fake credentials of one run. The token and key id are
// unique per run; the RSA key is shared because generating one is slow.
type credentials struct {
	token              string
	keyID              string
	serviceAccountJSON string
	userEmail          string
	keyLines           []string
}

func newCredentials(t *testing.T, key *rsa.PrivateKey, tokenURI string) credentials {
	t.Helper()

	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))

	c := credentials{
		token:     "SENTINEL-SCIM-TOKEN-" + randomHex(t, 24),
		keyID:     "sentinelkeyid" + randomHex(t, 20),
		userEmail: "admin@example.invalid",
	}

	sa, err := json.Marshal(map[string]string{
		"type":           "service_account",
		"project_id":     "fake-project",
		"private_key_id": c.keyID,
		"private_key":    keyPEM,
		"client_email":   "fake@fake-project.iam.gserviceaccount.com",
		"client_id":      "100000000000000000001",
		"auth_uri":       tokenURI,
		"token_uri":      tokenURI,
	})
	if err != nil {
		t.Fatalf("marshal service account: %v", err)
	}
	c.serviceAccountJSON = string(sa)

	// Every base64 line of the key body is a credential fragment in its own
	// right: whatever escaping a log handler applies, these survive intact.
	for line := range strings.SplitSeq(keyPEM, "\n") {
		if len(line) >= 16 && !strings.HasPrefix(line, "-----") {
			c.keyLines = append(c.keyLines, line)
		}
	}

	return c
}

// needles maps each credential fragment to a label for failure messages.
func (c credentials) needles() map[string]string {
	n := map[string]string{
		c.token: "the SCIM token",
		c.keyID: "the service-account private_key_id",
	}
	for i, line := range c.keyLines {
		n[line] = fmt.Sprintf("line %d of the private key", i+1)
	}

	return n
}

func assertNoCredential(t *testing.T, stream, out string, c credentials) {
	t.Helper()

	for needle, label := range c.needles() {
		if strings.Contains(out, needle) {
			t.Errorf("%s contains %s:\n%s", stream, label, excerpt(out, needle, c))
		}
	}
}

// excerpt returns the lines of out that contain needle, with every credential
// masked, so a failure report never repeats key material.
func excerpt(out, needle string, c credentials) string {
	var lines []string
	for line := range strings.SplitSeq(out, "\n") {
		if strings.Contains(line, needle) {
			if len(line) > 400 {
				line = line[:400] + "…"
			}
			lines = append(lines, "    "+mask(line, c))
		}
	}

	return strings.Join(lines, "\n")
}

// mask replaces every credential fragment in s with a marker.
func mask(s string, c credentials) string {
	for needle := range c.needles() {
		s = strings.ReplaceAll(s, needle, "<CREDENTIAL>")
	}

	return s
}

// fake serves, on one local port, the subset of AWS Secrets Manager, the
// Google OAuth token endpoint, the AWS SCIM API and the AWS Lambda Runtime API
// that the binaries reach before failing.
type fake struct {
	*httptest.Server

	secrets      map[string]string
	signedKeyIDs map[string]bool
	lambdaResult chan []byte
	done         chan struct{}
	bearers      []string
	invocations  int
	publicKey    *rsa.PublicKey
	mu           sync.Mutex
}

func newFake(t *testing.T, publicKey *rsa.PublicKey) *fake {
	t.Helper()

	f := &fake{
		secrets:      map[string]string{},
		signedKeyIDs: map[string]bool{},
		lambdaResult: make(chan []byte, 1),
		done:         make(chan struct{}),
		publicKey:    publicKey,
	}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))

	t.Cleanup(func() {
		// Release a Lambda runtime still parked on /next before Close waits
		// for in-flight requests.
		close(f.done)
		f.Close()
	})

	return f
}

// setSecrets loads the Secrets Manager fake with the names the template and
// the binaries use by default.
func (f *fake) setSecrets(c credentials) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.secrets["IDPSCIM_GWSServiceAccountFile"] = c.serviceAccountJSON
	f.secrets["IDPSCIM_GWSUserEmail"] = c.userEmail
	f.secrets["IDPSCIM_SCIMEndpoint"] = f.URL + "/scim/v2/"
	f.secrets["IDPSCIM_SCIMAccessToken"] = c.token
}

func (f *fake) serve(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Header.Get("X-Amz-Target") == "secretsmanager.GetSecretValue":
		f.getSecretValue(w, r)
	case r.URL.Path == "/token":
		f.token(w, r)
	case strings.HasPrefix(r.URL.Path, "/scim/v2/"):
		f.scim(w, r)
	case r.URL.Path == "/2018-06-01/runtime/invocation/next":
		f.nextInvocation(w, r)
	case strings.HasPrefix(r.URL.Path, "/2018-06-01/runtime/invocation/"):
		f.invocationResult(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (f *fake) getSecretValue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SecretID string `json:"SecretId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	f.mu.Lock()
	value, ok := f.secrets[in.SecretID]
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/x-amz-json-1.1")
	if !ok {
		w.Header().Set("X-Amzn-ErrorType", "ResourceNotFoundException")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = fmt.Fprintf(w, `{"__type":"ResourceNotFoundException","message":"no secret %q"}`, in.SecretID)
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]string{
		"ARN":          "arn:aws:secretsmanager:us-east-1:000000000000:secret:" + in.SecretID,
		"Name":         in.SecretID,
		"SecretString": value,
		"VersionId":    "00000000-0000-0000-0000-000000000000",
	})
}

// token records whether the JWT assertion was signed by the run's key, then
// rejects it, which ends every run at its first Google call.
func (f *fake) token(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err == nil {
		if keyID, ok := verifyAssertion(f.publicKey, r.PostForm.Get("assertion")); ok {
			f.mu.Lock()
			f.signedKeyIDs[keyID] = true
			f.mu.Unlock()
		}
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	_, _ = w.Write([]byte(`{"error":"invalid_grant","error_description":"rejected by the e2e fake"}`))
}

// scim records the bearer token, then rejects it with an error detail that
// echoes it back.
func (f *fake) scim(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")

	f.mu.Lock()
	f.bearers = append(f.bearers, token)
	f.mu.Unlock()

	w.Header().Set("Content-Type", "application/scim+json")
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"schemas": []string{"urn:ietf:params:scim:api:messages:2.0:Error"},
		"detail":  fmt.Sprintf("the bearer token %s is not valid", token),
		"status":  "401",
	})
}

// nextInvocation hands out one event, then parks every later call until the
// test ends, as the real Runtime API does between invocations.
func (f *fake) nextInvocation(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	n := f.invocations
	f.invocations++
	f.mu.Unlock()

	if n > 0 {
		select {
		case <-f.done:
		case <-r.Context().Done():
		}
		return
	}

	w.Header().Set("Lambda-Runtime-Aws-Request-Id", "00000000-0000-0000-0000-000000000001")
	w.Header().Set("Lambda-Runtime-Deadline-Ms", fmt.Sprint(time.Now().Add(runTimeout).UnixMilli()))
	w.Header().Set("Lambda-Runtime-Invoked-Function-Arn", "arn:aws:lambda:us-east-1:000000000000:function:idpscim-e2e")
	_, _ = w.Write([]byte(`{}`))
}

// invocationResult captures what the function reported for the invocation,
// whether a response or an error.
func (f *fake) invocationResult(w http.ResponseWriter, r *http.Request) {
	var body bytes.Buffer
	_, _ = body.ReadFrom(r.Body)

	select {
	case f.lambdaResult <- body.Bytes():
	default:
	}

	w.WriteHeader(http.StatusAccepted)
}

func (f *fake) sawSignedAssertion(keyID string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return f.signedKeyIDs[keyID]
}

func (f *fake) sawBearer(token string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()

	return slices.Contains(f.bearers, token)
}

// verifyAssertion checks that a JWT bearer assertion is RS256-signed by the
// key and returns its key id.
func verifyAssertion(publicKey *rsa.PublicKey, assertion string) (string, bool) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return "", false
	}

	rawHeader, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return "", false
	}

	var header struct {
		Alg string `json:"alg"`
		Kid string `json:"kid"`
	}
	if err := json.Unmarshal(rawHeader, &header); err != nil || header.Alg != "RS256" {
		return "", false
	}

	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return "", false
	}

	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature) != nil {
		return "", false
	}

	return header.Kid, true
}

// testKey generates one RSA key for the whole test; generation takes long
// enough that doing it per scenario would dominate the run time.
func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()

	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return key
}

func randomHex(t *testing.T, n int) string {
	t.Helper()

	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		t.Fatalf("random: %v", err)
	}

	return hex.EncodeToString(b)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// build compiles a main package of this module into dir and returns the path
// of the binary.
func build(t *testing.T, dir, pkg string) string {
	t.Helper()

	gomod, err := exec.CommandContext(t.Context(), "go", "env", "GOMOD").Output()
	if err != nil {
		t.Fatalf("go env GOMOD: %v", err)
	}

	out := filepath.Join(dir, filepath.Base(pkg))
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", out, "./"+pkg)
	cmd.Dir = filepath.Dir(strings.TrimSpace(string(gomod)))

	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./%s: %v\n%s", pkg, err, b)
	}

	return out
}
