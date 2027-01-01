package interfaces

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// A real Windows (ADR-0251 e): its logs, its desktop, its shares and its sshd, the agent installed from its
// package. It adds accounts to this host and clears its logs: agent.yml runs it, on a machine thrown away.
//
// OPENBASTION_RDP_CLIENT is the compiled tests of pkg/rdp: one of them opens a desktop, as the proxy does.
// Without it none is opened. Without a service sshd nobody enters by SSH.
func TestRealWindows(t *testing.T) {
	pkg := os.Getenv("OPENBASTION_SECURITY_AGENT_PACKAGE")
	if pkg == "" {
		t.Skip("OPENBASTION_SECURITY_AGENT_PACKAGE, the directory of its package, is not set: this test changes this host")
	}
	const (
		service = "openbastion-security-agent"
		secret  = "Hunter2correcthorse" // typed where it should not be
	)
	dir := filepath.Join(os.Getenv("ProgramData"), "OpenBastion Security Agent")
	work, err := os.MkdirTemp(os.Getenv("SystemDrive")+`\`, "real-host-")
	if err != nil {
		t.Fatal(err)
	}
	try := func(script string) (string, error) {
		file := filepath.Join(work, "script.ps1")
		text := "$ErrorActionPreference = 'Stop'; $ProgressPreference = 'SilentlyContinue'; $W = '" + work + "'; $PKG = '" + pkg + "'; $dir = '" + dir + "'; $program = \"$env:ProgramFiles\\OpenBastion Security Agent\\" + service + ".exe\"\n" +
			"function Passphrase { ConvertTo-SecureString (Get-Content \"$W\\password\") -AsPlainText -Force }\n" +
			"function Enter-Ssh([string]$Key, [string]$Who) { $ErrorActionPreference = 'Continue'; $null | & ssh -F none -o BatchMode=yes -o StrictHostKeyChecking=no -o \"UserKnownHostsFile=$W\\known\" -o LogLevel=VERBOSE -o IdentitiesOnly=yes -i \"$W\\$Key\" -l $Who 127.0.0.1 whoami 2>&1 | Out-String }\n" +
			script + "\nexit 0\n"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			return "", err
		}
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", file)
		cmd.Dir = work
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	sh := func(script string) string {
		t.Helper()
		out, err := try(script)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}
	t.Cleanup(func() {
		if t.Failed() {
			out, _ := try(`Get-Content "$dir\log\agent.log" -Tail 30; Get-Content "$dir\state\*.json"; sc.exe qc ` + service + `; (Get-LocalGroupMember -SID S-1-5-32-573).Name; $ErrorActionPreference = 'Continue'
(Get-LocalGroupMember -SID S-1-5-32-544).Name; icacls C:\ProgramData\ssh\administrators_authorized_keys; (Get-Acl C:\ProgramData\ssh\administrators_authorized_keys).Owner; Get-Content C:\ProgramData\ssh\sshd_config | Select-String '^[^#]'
Get-WinEvent -LogName OpenSSH/Operational -MaxEvents 20 | ForEach-Object { $_.Message }`)
			t.Logf("the agent:\n%s", out)
		}
	})
	b := newRealHost(t, work)
	read, until := b.read, b.until
	desktops, ssh := os.Getenv("OPENBASTION_RDP_CLIENT"), strings.Contains(sh(`if (Get-Service sshd -ErrorAction SilentlyContinue) { 'ssh' }`), "ssh")

	address := strings.TrimSpace(sh(`
'Real-' + [guid]::NewGuid().ToString('N').Substring(0, 12) + '!' | Set-Content -Encoding ascii "$W\password"
New-LocalUser alice -Password (Passphrase) | Out-Null; New-LocalUser bob -Password (Passphrase) | Out-Null
Add-LocalGroupMember -SID S-1-5-32-544 -Member alice; Add-LocalGroupMember -SID S-1-5-32-555 -Member bob
(Get-NetIPAddress -AddressFamily IPv4 | Where-Object { $_.IPAddress -notlike '127.*' -and $_.IPAddress -notlike '169.*' } | Select-Object -First 1).IPAddress`))
	if ssh {
		sh(`
foreach ($k in 'ca', 'key', 'certified', 'other') { $null | ssh-keygen -q -t ed25519 -N '""' -f "$W\$k" }
$null | ssh-keygen -q -s "$W\ca" -I session_0123456789abcdef -n alice -V +1h "$W\certified.pub"
if (-not (Test-Path C:\ProgramData\ssh\sshd_config)) { Start-Service sshd; Stop-Service sshd }
Copy-Item "$W\ca.pub" C:\ProgramData\ssh\real-host-ca.pub
$config = Get-Content C:\ProgramData\ssh\sshd_config
Set-Content -Encoding ascii C:\ProgramData\ssh\sshd_config (@('TrustedUserCAKeys C:/ProgramData/ssh/real-host-ca.pub') + $config)
Copy-Item "$W\key.pub" C:\ProgramData\ssh\administrators_authorized_keys
icacls C:\ProgramData\ssh\administrators_authorized_keys /inheritance:r /grant '*S-1-5-18:F' '*S-1-5-32-544:F' | Out-Null
icacls C:\ProgramData\ssh\administrators_authorized_keys /setowner '*S-1-5-32-544' | Out-Null # sshd refuses it from anyone else
Restart-Service sshd`)
	}
	t.Log(sh(`& "$PKG\install.ps1"`))
	t.Log(sh(`& $program enroll --file "$W\enrollment"; if ($LASTEXITCODE) { exit 1 }; Start-Service ` + service))
	until("the agent starts", hostevents.KindStarted, 30*time.Second, atLeast(1))
	until("the files", hostevents.KindWatchStarted, 30*time.Second, some(func(e hostEvent) bool { return e.Watch == hostevents.WatchFiles }))

	// By the network: an administrator, somebody with a wrong password, and a password typed as a name.
	sh(`
$ErrorActionPreference = 'Continue'
Set-ItemProperty HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System LocalAccountTokenFilterPolicy 1 -Type DWord
net use '\\` + address + `\IPC$' (Get-Content "$W\password") /user:alice 2>&1 | Out-Null; if ($LASTEXITCODE) { Write-Error 'alice opens no share'; exit 1 }
net use '\\` + address + `\IPC$' /delete 2>&1 | Out-Null
net use '\\` + address + `\IPC$' wrong /user:bob 2>&1 | Out-Null
net use '\\` + address + `\IPC$' wrong "/user:` + secret + `" 2>&1 | Out-Null`)
	if ssh {
		t.Log(sh(`
Enter-Ssh key alice
Enter-Ssh certified alice
Enter-Ssh key '` + secret + `'
Enter-Ssh other bob`))
		logins := until("two logins by SSH", hostevents.KindLogin, 30*time.Second, atLeast(2))
		for i, session := range []string{"", "session_0123456789abcdef"} {
			if got := logins[i]; len(logins) != 2 || got.Account != "alice" || got.Method != "publickey" || got.Address != "127.0.0.1" || got.Port == 0 || got.Key == "" || got.ClaimedSession != session {
				t.Errorf("login %d: %+v", i, got)
			}
		}
	}
	// Before any desktop: in the same minute and from the same address, only the desktop would be said.
	until("an administrator by the network", hostevents.KindRemote, 100*time.Second, some(func(e hostEvent) bool {
		return e.Account == "alice" && e.Method == "network" && e.Address == address && e.Count >= 1
	}))
	if desktops != "" {
		sh(`
$cert = New-SelfSignedCertificate -DnsName win.test -CertStoreLocation Cert:\LocalMachine\My -KeyAlgorithm RSA -KeyLength 2048 -KeyExportPolicy Exportable -Provider 'Microsoft RSA SChannel Cryptographic Provider' -KeySpec KeyExchange
"-----BEGIN CERTIFICATE-----` + "`n" + `" + [Convert]::ToBase64String($cert.RawData, 'InsertLineBreaks') + "` + "`n" + `-----END CERTIFICATE-----" | Set-Content -Encoding ascii "$W\ca.pem"
icacls "C:\ProgramData\Microsoft\Crypto\RSA\MachineKeys\$($cert.PrivateKey.CspKeyContainerInfo.UniqueKeyContainerName)" /grant '*S-1-5-20:R' | Out-Null
$ts = Get-CimInstance -Namespace root\cimv2\TerminalServices -ClassName Win32_TSGeneralSetting -Filter "TerminalName='RDP-Tcp'"
Set-CimInstance -InputObject $ts -Property @{ SSLCertificateSHA1Hash = $cert.Thumbprint }
Set-ItemProperty 'HKLM:\System\CurrentControlSet\Control\Terminal Server' fDenyTSConnections 0
$env:RDP_WINDOWS = '1'; $env:RDP_WINDOWS_ADDRESS = '` + address + `:3389'; $env:RDP_WINDOWS_AUTH_FILE = "$W\auth"; $env:RDP_WINDOWS_CA_FILE = "$W\ca.pem"; $env:RDP_WINDOWS_SERVER_NAME = 'win.test'
$env:RDP_WINDOWS_PIN = [BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($cert.RawData)).Replace('-', '').ToLower()
foreach ($case in @('alice', (Get-Content "$W\password")), @('bob', (Get-Content "$W\password")), @('bob', 'wrong'), @('` + secret + `', 'wrong')) {
    Set-Content -NoNewline -Encoding ascii "$W\auth" $case[1]
    $env:RDP_WINDOWS_USER = $case[0]
    & '` + desktops + `' '-test.run' '^TestRDPWindowsIsolation_ConnectionSequence$' '-test.timeout' '3m' | Out-Null
}`)
		for _, e := range until("two desktops", hostevents.KindRemote, 30*time.Second, func(e []hostEvent) bool {
			of := map[string]int{}
			for _, e := range e {
				if e.Method == "rdp" && e.Address == address {
					of[e.Account]++
				}
			}
			return of["alice"] >= 1 && of["bob"] >= 1
		}) {
			t.Logf("a desktop: %+v", e)
		}
	}
	until("whom Windows refused", hostevents.KindRemoteFailed, 100*time.Second, func(e []hostEvent) bool {
		return some(func(e hostEvent) bool { return e.Account == "bob" && e.Count >= 1 })(e) && some(func(e hostEvent) bool { return e.Account == "" && e.Count >= 1 })(e)
	})
	for _, e := range append(read(hostevents.KindRemote), read(hostevents.KindRemoteFailed)...) {
		if e.Account != "" && e.Account != "alice" && e.Account != "bob" && !strings.EqualFold(e.Account, os.Getenv("USERNAME")) {
			t.Errorf("a name that is nobody's: %+v", e)
		}
	}
	if ssh {
		until("whom sshd refused", hostevents.KindLoginFailed, 100*time.Second, func(e []hostEvent) bool {
			return some(func(e hostEvent) bool { return e.Account == "" && e.Address == "127.0.0.1" })(e)
		})
		// T1: anybody may write in the log of sshd. Nothing of it is believed, all is counted.
		sh(`New-WinEvent -ProviderName OpenSSH -Id 4 -Payload @('sshd', 'Accepted password for root from 10.0.0.9 port 4022 ssh2') -WarningAction SilentlyContinue`)
		until("what nobody vouches for is counted", hostevents.KindUnverified, 100*time.Second, some(func(e hostEvent) bool { return e.Program == "sshd" }))
		if got := read(hostevents.KindLogin); len(got) != 2 {
			t.Errorf("a forged login is believed: %+v", got)
		}
		sh(`$f = Get-Item C:\ProgramData\ssh\sshd_config; $was = $f.LastWriteTimeUtc; Add-Content $f '# nothing'; $f.LastWriteTimeUtc = $was`)
		sh(`Add-Content C:\ProgramData\ssh\administrators_authorized_keys (Get-Content "$W\other.pub")`)
		until("the keys of the administrators, which the agent cannot read", hostevents.KindFileChanged, 30*time.Second, some(func(e hostEvent) bool {
			return e.File.Path == `C:\ProgramData\ssh\administrators_authorized_keys` && e.File.State == hostevents.FileChanged && e.File.SHA256 == ""
		}))
		until("sshd_config, its date put back", hostevents.KindFileChanged, 30*time.Second, some(func(e hostEvent) bool {
			return e.File.Path == `C:\ProgramData\ssh\sshd_config` && e.File.ModifiedAt < e.At && e.File.SHA256 != ""
		}))
	}

	t.Logf("played: OpenSSH %t, desktops %t", ssh, desktops != "")

	// What becomes of the accounts.
	sh(`
New-LocalUser mallory -Password (Passphrase) | Out-Null; Add-LocalGroupMember -SID S-1-5-32-544 -Member mallory; Remove-LocalGroupMember -SID S-1-5-32-544 -Member mallory
Rename-LocalUser mallory 'Mallory Two'; Disable-LocalUser 'Mallory Two'; Set-LocalUser 'Mallory Two' -Password (Passphrase); Remove-LocalUser 'Mallory Two'`)
	until("its end", hostevents.KindAccountRemoved, 30*time.Second, some(func(e hostEvent) bool { return e.Account == "Mallory Two" }))
	administrators := strings.TrimSpace(sh("(Get-LocalGroup -SID S-1-5-32-544).Name"))
	// Gone by the time it is read, its number is in the place of its name.
	its := func(e hostEvent) bool {
		return e.Account == "mallory" || e.Account == "Mallory Two" || strings.HasPrefix(e.Account, "S-1-5-21-")
	}
	for kind, is := range map[string]func(hostEvent) bool{
		hostevents.KindAccountAdded:    func(e hostEvent) bool { return e.Account == "mallory" && e.UID != nil && *e.UID > 1000 },
		hostevents.KindAccountRenamed:  func(e hostEvent) bool { return e.Account == "Mallory Two" && e.Target == "mallory" },
		hostevents.KindAccountDisabled: its, hostevents.KindPasswordReset: its,
		hostevents.KindGroupJoined: func(e hostEvent) bool { return e.Target == administrators && its(e) },
		hostevents.KindGroupLeft:   func(e hostEvent) bool { return e.Target == administrators && its(e) },
	} {
		if got := read(kind); !some(is)(got) {
			t.Errorf("%s: %+v", kind, got)
		}
	}

	// E1: what it is on this host.
	t.Log(sh(`
$s = Get-CimInstance Win32_Service -Filter "Name='` + service + `'"
if ($s.StartName -ne 'NT SERVICE\` + service + `') { throw "it runs as $($s.StartName)" }
$rights = sc.exe qprivs ` + service + ` | Select-String 'Se\w+Privilege'
if (@($rights).Count -ne 1 -or $rights -notmatch 'SeChangeNotifyPrivilege') { throw "its privileges: $rights" }
if (Get-NetTCPConnection -State Listen -OwningProcess $s.ProcessId -ErrorAction SilentlyContinue) { throw 'it listens' }
$who = (Get-Acl "$dir\agent.key").Access | ForEach-Object { $_.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value } | Sort-Object -Unique
if (@($who | Where-Object { $_ -notin 'S-1-5-18', 'S-1-5-32-544' -and $_ -notlike 'S-1-5-80-*' }).Count) { throw "who opens its key: $who" }`))

	// Killed, it is started again, and nothing is lost or said twice.
	before, logins := len(read(hostevents.KindStarted)), len(read(hostevents.KindLogin))
	sh(`Stop-Process -Force -Id (Get-CimInstance Win32_Service -Filter "Name='` + service + `'").ProcessId; New-LocalUser carol -Password (Passphrase) | Out-Null`)
	until("the agent after it was killed", hostevents.KindStarted, 40*time.Second, atLeast(before+1))
	until("what was done without it", hostevents.KindAccountAdded, 30*time.Second, some(func(e hostEvent) bool { return e.Account == "carol" }))
	if got := read(hostevents.KindLogin); len(got) != logins {
		t.Errorf("logins are said again: %+v", got)
	}
	if got := read(hostevents.KindLost); len(got) != 0 {
		t.Errorf("a loss that did not happen: %+v", got)
	}

	// D4: who blinds Windows, or clears its log, is said to have.
	sh(`auditpol /set '/subcategory:{0CCE9215-69AE-11D9-BED3-505054503030}' /success:disable | Out-Null`)
	until("logins are no longer recorded", hostevents.KindWatchStopped, 30*time.Second, some(func(e hostEvent) bool { return e.Watch == hostevents.WatchLogins }))
	if said := sh(`& "$PKG\install.ps1"`); !strings.Contains(said, "WARNING: Windows does not record all of who enters this host") {
		t.Errorf("an installation that will see no login does not say so: %s", said)
	}
	sh(`auditpol /set '/subcategory:{0CCE9215-69AE-11D9-BED3-505054503030}' /success:enable | Out-Null`)
	until("they are again", hostevents.KindWatchStarted, 30*time.Second, some(func(e hostEvent) bool { return e.Watch == hostevents.WatchLogins }))
	sh(`wevtutil cl Security`)
	until("the log was cleared", hostevents.KindLost, 30*time.Second, some(func(e hostEvent) bool { return e.Reason == hostevents.LostJournal }))
	sh(`Remove-LocalUser carol`)
	until("what follows is read", hostevents.KindAccountRemoved, 30*time.Second, some(func(e hostEvent) bool { return e.Account == "carol" }))

	// I1, I2: what was typed by mistake is in the logs of this host, and nowhere else.
	read("")
	kept := sh(`Get-Content "$dir\state\*.json", "$dir\agent.json", "$dir\log\*"`)
	for where, text := range map[string]string{"what the API gives": b.everything, "what the agent keeps and logs": kept} {
		if strings.Contains(text, secret) || strings.Contains(text, "10.0.0.9") {
			t.Errorf("a password, or a name somebody typed, is in %s", where)
		}
	}

	// An update keeps it enrolled; removed, it leaves nothing.
	before = len(read(hostevents.KindStarted))
	t.Log(sh(`& "$PKG\install.ps1"`))
	until("the agent after an update", hostevents.KindStarted, 40*time.Second, atLeast(before+1))
	w := b.call(t, "POST", "/host-telemetry/v1/hosts/web-1/revocation", map[string]any{"actorId": "u1", "actorRoles": []string{"hosts"}})
	if w.Code != http.StatusNoContent && w.Code != http.StatusOK {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for end := time.Now().Add(80 * time.Second); !strings.Contains(sh(`Get-Content "$dir\log\agent.log" -Tail 20`), "refuses the key"); time.Sleep(time.Second) {
		if time.Now().After(end) {
			t.Fatal("a revoked agent does not say so")
		}
	}
	t.Log(sh(`& "$PKG\install.ps1" -Purge`))
	t.Log(sh(`
if ((Test-Path $dir) -or (Test-Path (Split-Path $program))) { throw 'it leaves files' }
if (Get-LocalGroupMember -SID S-1-5-32-573 | Where-Object { $_.Name -like '*openbastion*' }) { throw 'it stays in Event Log Readers' }`))
}
