package gcloud

import "testing"

func TestParseBlkid(t *testing.T) {
	for _, tc := range []struct {
		out string
		has bool
		ok  bool
	}{
		{`/dev/sdb: UUID="1-2" TYPE="ext4"` + "\nblkid-exit=0", true, true},
		{"blkid-exit=2", false, true},
		{"", false, false},
		{"blkid-exit=8", false, false},
		{"sudo: blkid: command not found\nblkid-exit=1", false, false},
	} {
		has, err := parseBlkid(tc.out)
		if has != tc.has || (err == nil) != tc.ok {
			t.Errorf("%q: got %v, %v", tc.out, has, err)
		}
	}
}

func TestParseBootDisk(t *testing.T) {
	const url = "https://www.googleapis.com/compute/v1/projects/p/zones/z/disks/"
	name, err := parseBootDisk([]byte(`{"disks": [{"source": "` + url + `data"}, {"boot": true, "source": "` + url + `vm"}]}`))
	if err != nil || name != "vm" {
		t.Errorf("got %q, %v", name, err)
	}
	if name, err := parseBootDisk([]byte(`{"disks": [{"source": "` + url + `data"}]}`)); err == nil {
		t.Errorf("got %q without a boot disk", name)
	}
}
