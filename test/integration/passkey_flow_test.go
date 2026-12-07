package integration_test

// ADR-0176 on real processes: a passkey — a discoverable credential whose user was verified —
// signs in without a password, through the Gateway, a strict role included; what is not one is
// refused: a security key, an assertion without the user's verification, the handle of another
// account. A directory account is read again from a real OpenLDAP at each passkey login.

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	flagUV = 0x04
	flagBE = 0x08
	flagBS = 0x10
)

// passkeyStart is POST /auth/passkey/start through the Gateway: its challenge and options.
func passkeyStart(t *testing.T, gatewayURL string) (string, map[string]any) {
	t.Helper()
	s, out := postJSONTo(t, gatewayURL+"/auth/passkey/start", map[string]any{})
	if s != http.StatusOK || out["challenge"] == nil || out["webauthn"] == nil {
		t.Fatalf("passkey start: %d %v", s, out)
	}
	return out["challenge"].(string), out["webauthn"].(map[string]any)
}

func passkeyVerify(t *testing.T, gatewayURL, challenge string, credential map[string]any) (int, string) {
	t.Helper()
	s, out := postJSONTo(t, gatewayURL+"/auth/passkey/verify", map[string]any{"challenge": challenge, "credential": credential})
	token, _ := out["accessToken"].(string)
	return s, token
}

// enrollPasskey enrolls key, of kind, for the account whose login answered challenge; it returns the
// user handle the registration's options named.
func enrollPasskey(t *testing.T, gatewayURL, authnURL, source, loginName, challenge, kind string, key *softKey, origin string) (string, int) {
	t.Helper()
	_, issued := postJSONTo(t, authnURL+"/auth/v1/mfa/enrollment-codes", map[string]string{"source": source, "loginName": loginName})
	ec, _ := issued["enrollmentCode"].(string)
	s, e := postJSONTo(t, gatewayURL+"/auth/mfa/enroll", map[string]string{"challenge": challenge, "enrollmentCode": ec, "factor": "webauthn", "kind": kind})
	if s != http.StatusOK || e["webauthn"] == nil {
		t.Fatalf("enroll %s: %d %v", kind, s, e)
	}
	pk := e["webauthn"].(map[string]any)["publicKey"].(map[string]any)
	sel, _ := pk["authenticatorSelection"].(map[string]any)
	if kind == "passkey" && (sel["residentKey"] != "required" || sel["userVerification"] != "required") {
		t.Fatalf("a passkey's options: %v", sel)
	}
	handle := pk["user"].(map[string]any)["id"].(string)
	s, _ = postJSONTo(t, gatewayURL+"/auth/mfa/webauthn/enroll/confirm", map[string]any{"challenge": challenge, "credential": key.create(t, e["webauthn"], origin), "deviceName": "Téléphone"})
	return handle, s
}

func TestPasskeyFlow_APasskeySignsInAlone_WhatIsNotOneIsRefused(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-176")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-176")
	const origin, rpID = "http://localhost:5173", "localhost"
	base := []string{"SKIP_DEMO_SEED=1", "MFA_SECRET_KEY_HEX=" + testKMSKeyHex(t), "MFA_REQUIRED_ROLES=dba", "MFA_PHISHING_RESISTANT_ROLES=platform-admin"}
	webauthnEnv := append(append([]string{}, base...), "WEBAUTHN_RP_ID="+rpID, "WEBAUTHN_ORIGINS="+origin)

	t.Run("the passkey login is on or off, and on needs WebAuthn", func(t *testing.T) {
		for name, env := range map[string][]string{
			"a value that is not one": append(append([]string{}, webauthnEnv...), "WEBAUTHN_PASSKEY_LOGIN=yes"),
			"on without WebAuthn":     append(append([]string{}, base[:3]...), "WEBAUTHN_PASSKEY_LOGIN=on"),
		} {
			out := runUntilExit(t, root, authnBin, append([]string{"PORT=19783", "AUDIT_URL=" + auditSinkURL()}, env...)...)
			if !strings.Contains(out, "WEBAUTHN_PASSKEY_LOGIN") {
				t.Fatalf("%s: the refusal does not name WEBAUTHN_PASSKEY_LOGIN:\n%s", name, out)
			}
		}
	})

	authn := startService(t, root, authnBin, "19781", append(webauthnEnv, "WEBAUTHN_PASSKEY_LOGIN=on")...)
	gateway := startService(t, root, gatewayBin, "19782", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	run := fmt.Sprint(time.Now().UnixNano())
	admin, dba := "root-"+run, "dba-"+run
	for user, role := range map[string]string{admin: "platform-admin", dba: "dba"} {
		if s, out := postJSONTo(t, authn.baseURL+"/auth/v1/users", map[string]any{"username": user, "displayName": user, "password": "pw-" + user, "roles": []string{role}}); s != http.StatusCreated {
			t.Fatalf("create %s: %d %v", user, s, out)
		}
	}
	login := func(user string) string {
		t.Helper()
		s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": user, "password": "pw-" + user})
		if s != http.StatusUnauthorized || out["challenge"] == nil {
			t.Fatalf("login %s: %d %v, want a challenge", user, s, out)
		}
		return out["challenge"].(string)
	}

	passkey := newSoftKey(t)
	passkey.flags = flagUV | flagBE | flagBS
	var adminHandle string
	t.Run("a passkey is enrolled only with its user verified", func(t *testing.T) {
		unverified := newSoftKey(t)
		if _, s := enrollPasskey(t, gateway.baseURL, authn.baseURL, "local", admin, login(admin), "passkey", unverified, origin); s != http.StatusUnauthorized {
			t.Fatalf("a passkey whose user was not verified: %d", s)
		}
		var s int
		adminHandle, s = enrollPasskey(t, gateway.baseURL, authn.baseURL, "local", admin, login(admin), "passkey", passkey, origin)
		if s != http.StatusOK || adminHandle == "" {
			t.Fatalf("a passkey: %d", s)
		}
	})

	t.Run("the passkey alone signs a strict role in; the challenge serves once", func(t *testing.T) {
		ch, opts := passkeyStart(t, gateway.baseURL)
		pk := opts["publicKey"].(map[string]any)
		if pk["allowCredentials"] != nil || pk["userVerification"] != "required" {
			t.Fatalf("the start names an account or does not ask for the user: %v", pk)
		}
		cred := passkey.get(t, opts, origin, "", 1, adminHandle, true)
		s, token := passkeyVerify(t, gateway.baseURL, ch, cred)
		if s != http.StatusOK || token == "" {
			t.Fatalf("the passkey: %d", s)
		}
		username, roles := whoIs(t, authn.baseURL, token)
		if username != admin || fmt.Sprint(roles) != "[platform-admin]" {
			t.Fatalf("token: %s %v", username, roles)
		}
		if s, _ := passkeyVerify(t, gateway.baseURL, ch, passkey.get(t, opts, origin, "", 1, adminHandle, true)); s != http.StatusUnauthorized {
			t.Fatalf("a spent challenge: %d", s)
		}
	})

	// dba holds a security key: a second factor only.
	securityKey := newSoftKey(t)
	dbaHandle, s := enrollPasskey(t, gateway.baseURL, authn.baseURL, "local", dba, login(dba), "", securityKey, origin)
	if s != http.StatusOK {
		t.Fatalf("dba's security key: %d", s)
	}
	t.Run("what is not a passkey of its account is refused", func(t *testing.T) {
		withoutUV := &softKey{priv: passkey.priv, id: passkey.id, counter: passkey.counter, flags: flagBE | flagBS}
		for name, answer := range map[string]func(map[string]any) map[string]any{
			"a security key, alone":         func(o map[string]any) map[string]any { return securityKey.get(t, o, origin, "", 1, dbaHandle, true) },
			"the user not verified":         func(o map[string]any) map[string]any { return withoutUV.get(t, o, origin, "", 50, adminHandle, true) },
			"the handle of another account": func(o map[string]any) map[string]any { return passkey.get(t, o, origin, "", 1, dbaHandle, true) },
			"no handle":                     func(o map[string]any) map[string]any { return passkey.get(t, o, origin, "", 1, "", true) },
			"another origin (a phishing site)": func(o map[string]any) map[string]any {
				return passkey.get(t, o, "http://localhost:6666", "", 1, adminHandle, true)
			},
			"a signature not the key's": func(o map[string]any) map[string]any { return passkey.get(t, o, origin, "", 1, adminHandle, false) },
			"a key of no one": func(o map[string]any) map[string]any {
				return newSoftKey(t).get(t, o, origin, "", 1, adminHandle, true)
			},
		} {
			ch, opts := passkeyStart(t, gateway.baseURL)
			if s, token := passkeyVerify(t, gateway.baseURL, ch, answer(opts)); s != http.StatusUnauthorized || token != "" {
				t.Fatalf("%s: %d", name, s)
			}
		}
		// Counter-proof: the passkey itself, its counter past every try above, still signs in.
		passkey.counter = withoutUV.counter
		ch, opts := passkeyStart(t, gateway.baseURL)
		if s, _ := passkeyVerify(t, gateway.baseURL, ch, passkey.get(t, opts, origin, "", 1, adminHandle, true)); s != http.StatusOK {
			t.Fatalf("the passkey after the refusals: %d", s)
		}
	})

	t.Run("a passkey is a second factor too, and the lists say its kind", func(t *testing.T) {
		s, out := postJSONTo(t, gateway.baseURL+"/auth/login", map[string]string{"username": admin, "password": "pw-" + admin})
		if s != http.StatusUnauthorized || out["webauthn"] == nil {
			t.Fatalf("login: %d %v", s, out)
		}
		s, done := postJSONTo(t, gateway.baseURL+"/auth/mfa/webauthn/verify", map[string]any{"challenge": out["challenge"], "credential": passkey.get(t, out["webauthn"], origin, "", 1, "", true)})
		if s != http.StatusOK || done["accessToken"] == nil {
			t.Fatalf("the passkey as a second factor: %d %v", s, done)
		}
		_, listed := postJSONTo(t, authn.baseURL+"/auth/v1/mfa/keys", map[string]string{"username": admin})
		keys, _ := listed["keys"].([]any)
		if len(keys) != 1 || keys[0].(map[string]any)["kind"] != "passkey" {
			t.Fatalf("the administrator's list: %v", listed)
		}
		req, _ := http.NewRequest(http.MethodGet, gateway.baseURL+"/auth/me/devices", nil)
		req.Header.Set("Authorization", "Bearer "+done["accessToken"].(string))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var got struct{ Devices []map[string]any }
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&got) != nil || len(got.Devices) != 1 ||
			got.Devices[0]["kind"] != "passkey" || got.Devices[0]["backupEligible"] != true || got.Devices[0]["backedUp"] != true {
			t.Fatalf("the holder's list: %d %v", resp.StatusCode, got)
		}
	})

	t.Run("the passkey logins are in the audit, and no assertion in any log", func(t *testing.T) {
		var actions []string
		for _, e := range sunk(admin) {
			actions = append(actions, e.Action)
		}
		got := strings.Join(actions, " ")
		if !strings.Contains(got, "auth.login_passkey") || !strings.Contains(got, "auth.login_refused") {
			t.Fatalf("the audit of %s: %s", admin, got)
		}
		for _, secret := range []string{b64.EncodeToString(passkey.id), adminHandle, "authenticatorData", "clientDataJSON"} {
			if strings.Contains(authn.out.String(), secret) || strings.Contains(gateway.out.String(), secret) {
				t.Fatalf("%q is in a service's log", secret)
			}
		}
	})
}

// A directory account signs in with its passkey: the roles are its groups' now, read from the
// directory with the service account; out of its groups, or gone from the directory, refused.
func TestPasskeyFlow_ADirectoryAccount_IsReadAgainFromARealOpenLDAP(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-176")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-176")
	const origin, rpID = "http://localhost:5173", "localhost"
	pw := map[string]string{"svc": "Svc-Bastion-pass 1", "alice": "Alice-Pass 0123", "bob": "Bob-Pass-0123", "carol": "Carol-Pass-0123", "twin": "Twin-Pass-0123", "admin": "Admin-Pass-0123"}
	seed := t.TempDir()
	writeDirectoryPKI(t, seed)
	data := openLDAPData
	for k, v := range pw {
		data = strings.ReplaceAll(data, "{{"+k+"}}", v)
	}
	writeFile(t, seed, "data.ldif", data, 0o644)
	writeFile(t, seed, "admin-password", pw["admin"], 0o644)
	container, addr := startDirectory(t, root, "openldap", seed, "389")
	waitUntil(t, 60*time.Second, "slapd to start", func() bool { return strings.Contains(directoryLogs(container), "slapd starting") })
	// modify changes the directory as its administrator would.
	modify := func(ldif string) {
		t.Helper()
		cmd := exec.Command("docker", "exec", "-i", "-e", "LDAPTLS_CACERT=/etc/ldap/certs/ca.pem", container,
			"ldapmodify", "-x", "-ZZ", "-H", "ldap://127.0.0.1", "-D", "cn=admin,dc=example,dc=test", "-w", pw["admin"])
		cmd.Stdin = strings.NewReader(ldif)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("ldapmodify: %v\n%s", err, out)
		}
	}

	conf := t.TempDir()
	svcFile := writeFile(t, conf, "bind-password", pw["svc"]+"\n", 0o600)
	roleMap := writeFile(t, conf, "roles.json", `{"cn=bastion-admins,ou=groups,dc=example,dc=test": ["platform-admin"]}`, 0o600)
	authn := startService(t, root, authnBin, "19784", "SKIP_DEMO_SEED=1", "LDAP_URL=ldap://"+addr, "LDAP_CA_FILE="+filepath.Join(seed, "ca.pem"), "LDAP_SCHEMA=rfc",
		"LDAP_BIND_DN=cn=svc-bastion,ou=service,dc=example,dc=test", "LDAP_BIND_PASSWORD_FILE="+svcFile,
		"LDAP_USER_BASE_DN=dc=example,dc=test", "LDAP_GROUP_BASE_DN=ou=groups,dc=example,dc=test", "LDAP_ROLE_MAP_FILE="+roleMap,
		"MFA_SECRET_KEY_HEX="+testKMSKeyHex(t), "MFA_PHISHING_RESISTANT_ROLES=platform-admin",
		"WEBAUTHN_RP_ID="+rpID, "WEBAUTHN_ORIGINS="+origin, "WEBAUTHN_PASSKEY_LOGIN=on")
	gateway := startService(t, root, gatewayBin, "19785", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")

	var challenge string
	waitUntil(t, 30*time.Second, "the directory to answer", func() bool {
		s, out := postJSONTo(t, gateway.baseURL+"/auth/ldap/login", map[string]string{"username": "alice", "password": pw["alice"]})
		challenge, _ = out["challenge"].(string)
		return s == http.StatusUnauthorized && challenge != ""
	})
	key := newSoftKey(t)
	key.flags = flagUV
	handle, s := enrollPasskey(t, gateway.baseURL, authn.baseURL, "ldap", "alice", challenge, "passkey", key, origin)
	if s != http.StatusOK {
		t.Fatalf("alice's passkey: %d", s)
	}
	signIn := func() (int, string) {
		ch, opts := passkeyStart(t, gateway.baseURL)
		return passkeyVerify(t, gateway.baseURL, ch, key.get(t, opts, origin, "", 1, handle, true))
	}

	s, token := signIn()
	if s != http.StatusOK {
		t.Fatalf("a directory account's passkey: %d", s)
	}
	if username, roles := whoIs(t, authn.baseURL, token); !uuidPattern.MatchString(username) || fmt.Sprint(roles) != "[platform-admin]" {
		t.Fatalf("token: %s %v", username, roles)
	}
	// Out of the group that gives a role: refused, with no password asked of the directory.
	modify("dn: cn=bastion-admins,ou=groups,dc=example,dc=test\nchangetype: modify\ndelete: member\nmember: uid=alice,ou=people,dc=example,dc=test\n-\nadd: member\nmember: uid=carol,ou=people,dc=example,dc=test\n")
	if s, _ := signIn(); s != http.StatusUnauthorized {
		t.Fatalf("out of its group: %d", s)
	}
	modify("dn: cn=bastion-admins,ou=groups,dc=example,dc=test\nchangetype: modify\nadd: member\nmember: uid=alice,ou=people,dc=example,dc=test\n")
	if s, _ := signIn(); s != http.StatusOK {
		t.Fatalf("back in its group: %d", s)
	}
	// Gone from the directory: refused.
	modify("dn: uid=alice,ou=people,dc=example,dc=test\nchangetype: delete\n")
	if s, _ := signIn(); s != http.StatusUnauthorized {
		t.Fatalf("gone from the directory: %d", s)
	}
	// The directory down: no token, and not a refusal.
	_ = exec.Command("docker", "stop", "-t", "1", container).Run()
	if s, _ := signIn(); s != http.StatusServiceUnavailable {
		t.Fatalf("the directory down: %d", s)
	}
}

// Against a real Active Directory (Samba): the account is found again by its objectGUID — the
// bytes AD keeps, from the form OpenBastion writes — and an account disabled in AD is refused.
func TestPasskeyFlow_AnADAccount_IsFoundByItsGUID_AndRefusedOnceDisabled(t *testing.T) {
	root := repoRoot(t)
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-176")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-176")
	const origin, rpID = "http://localhost:5173", "localhost"
	pw := map[string]string{"admin": "Adm1n-Pass-0123!", "svc": "Svc-Bastion-0123!", "alice": "Alice-Pass-0123!"}
	seed := t.TempDir()
	writeDirectoryPKI(t, seed)
	writeFile(t, seed, "admin-password", pw["admin"], 0o644)
	writeFile(t, seed, "setup.sh", fmt.Sprintf(`set -e
samba-tool user create svc-bastion '%s' >/dev/null
samba-tool user create alice '%s' >/dev/null
samba-tool group add bastion-admins >/dev/null
samba-tool group addmembers bastion-admins alice >/dev/null
`, pw["svc"], pw["alice"]), 0o644)
	container, addr := startDirectory(t, root, "samba", seed, "636")
	waitUntil(t, 180*time.Second, "the domain controller to be provisioned", func() bool {
		return strings.Contains(directoryLogs(container), "samba: ready to start")
	})
	samba := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("docker", append([]string{"exec", container, "samba-tool"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("samba-tool %v: %v %s", args, err, out)
		}
	}

	conf := t.TempDir()
	authn := startService(t, root, authnBin, "19786", "SKIP_DEMO_SEED=1", "LDAP_URL=ldaps://"+addr, "LDAP_CA_FILE="+filepath.Join(seed, "ca.pem"), "LDAP_SCHEMA=ad",
		"LDAP_BIND_DN=CN=svc-bastion,CN=Users,DC=example,DC=test", "LDAP_BIND_PASSWORD_FILE="+writeFile(t, conf, "bind-password", pw["svc"], 0o600),
		"LDAP_USER_BASE_DN=CN=Users,DC=example,DC=test", "LDAP_GROUP_BASE_DN=DC=example,DC=test",
		"LDAP_ROLE_MAP_FILE="+writeFile(t, conf, "roles.json", `{"CN=bastion-admins,CN=Users,DC=example,DC=test": ["platform-admin"]}`, 0o600),
		"MFA_SECRET_KEY_HEX="+testKMSKeyHex(t), "MFA_PHISHING_RESISTANT_ROLES=platform-admin",
		"WEBAUTHN_RP_ID="+rpID, "WEBAUTHN_ORIGINS="+origin, "WEBAUTHN_PASSKEY_LOGIN=on")
	gateway := startService(t, root, gatewayBin, "19787", "AUTHENTICATION_URL="+authn.baseURL, "CLIENT_LOGIN_BURST=100")
	var challenge string
	waitUntil(t, 60*time.Second, "the domain controller to answer", func() bool {
		s, out := postJSONTo(t, gateway.baseURL+"/auth/ldap/login", map[string]string{"username": "alice", "password": pw["alice"]})
		challenge, _ = out["challenge"].(string)
		return s == http.StatusUnauthorized && challenge != ""
	})
	key := newSoftKey(t)
	key.flags = flagUV
	handle, s := enrollPasskey(t, gateway.baseURL, authn.baseURL, "ldap", "alice", challenge, "passkey", key, origin)
	if s != http.StatusOK {
		t.Fatalf("alice's passkey: %d", s)
	}
	signIn := func() int {
		ch, opts := passkeyStart(t, gateway.baseURL)
		s, _ := passkeyVerify(t, gateway.baseURL, ch, key.get(t, opts, origin, "", 1, handle, true))
		return s
	}
	if s := signIn(); s != http.StatusOK {
		t.Fatalf("an AD account's passkey: %d", s)
	}
	samba("user", "disable", "alice")
	if s := signIn(); s != http.StatusUnauthorized {
		t.Fatalf("disabled in AD: %d", s)
	}
	samba("user", "enable", "alice")
	if s := signIn(); s != http.StatusOK {
		t.Fatalf("enabled again: %d", s)
	}
}
