package backup

import "testing"

func TestValidRepoURL(t *testing.T) {
	good := []string{
		"ssh://u123456@u123456.your-storagebox.de:23/./backup/photos",
		"ssh://borg@192.168.1.5/srv/borg",
		"ssh://borg@[fd00:0:0:0:0:0:0:1]:2222/srv/borg",
		"ssh://borg.user@nas.local/./repo",
	}
	for _, u := range good {
		if err := validRepoURL("ssh", u); err != nil {
			t.Errorf("%q refused: %v", u, err)
		}
	}
	bad := []string{
		"ssh://-oProxyCommand=touch$IFS/tmp/x@host/repo",
		"ssh://-oProxyCommand=x@host:22/repo",
		"ssh://%2DoProxyCommand=x@host/repo",
		"ssh://user@-oProxyCommand=x/repo",
		"ssh://user@host_x/repo",
		"ssh://user@host:0/repo",
		"ssh://user@host:022/repo",
		"ssh://user@host:/repo",
		"ssh://us;er@host/repo",
		"ssh://user:pw@host/repo",
		"ssh://host/repo",
		"ssh://user@host/",
		"user@host:repo",
		"-ssh://user@host/repo",
		"ssh://user@host/repo::x",
	}
	for _, u := range bad {
		if err := validRepoURL("ssh", u); err == nil {
			t.Errorf("%q accepted", u)
		}
	}
	if err := validRepoURL("local", "/srv/borg/repo"); err != nil {
		t.Errorf("local refused: %v", err)
	}
	for _, u := range []string{"relative", "/srv/../x", "/", "/a::b"} {
		if validRepoURL("local", u) == nil {
			t.Errorf("local %q accepted", u)
		}
	}
}

func TestValidFolderRepoName(t *testing.T) {
	for _, n := range []string{"photos", "Meine Bilder", "a:b", "-dash", "Musik (alt)"} {
		if !validFolderRepoName(n) {
			t.Errorf("%q refused", n)
		}
	}
	for _, n := range []string{"", ".", "..", "a::b", "x::", "end:", "a/b", "tab\tx", "nl\nx"} {
		if validFolderRepoName(n) {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestSSHAuthoritySafe(t *testing.T) {
	for _, u := range []string{"ssh://u1@box.example.de:23/./base/Meine Bilder", "ssh://borg@10.0.0.2/srv/x", "ssh://borg@[fd00::1]:22/x"} {
		if !sshAuthoritySafe(u) {
			t.Errorf("%q refused", u)
		}
	}
	for _, u := range []string{"ssh://-oProxyCommand=x@host/r", "ssh://user@-oX/r", "ssh://host/r", "ssh://u@h:0/r", "ssh://u@h:x/r", "/local", "ssh://u@[fd00::1/r"} {
		if sshAuthoritySafe(u) {
			t.Errorf("%q accepted", u)
		}
	}
}
