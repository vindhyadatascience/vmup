package gcloud

import "testing"

func TestParseBlkid(t *testing.T) {
	for _, tc := range []struct {
		out string
		fs  string
		ok  bool
	}{
		{`/dev/sdb: UUID="1-2" TYPE="ext4"` + "\nblkid-exit=0", "ext4", true},
		{`/dev/sdb: LABEL="data" UUID="1-2" BLOCK_SIZE="4096" TYPE="xfs"` + "\nblkid-exit=0", "xfs", true},
		{`/dev/sdb: SEC_TYPE="ext2" UUID="1-2" TYPE="ext3"` + "\nblkid-exit=0", "ext3", true},
		{`/dev/sdb: PTUUID="1-2" PTTYPE="gpt"` + "\nblkid-exit=0", "auto", true},
		{"blkid-exit=2", "", true},
		{"", "", false},
		{"blkid-exit=8", "", false},
		{"sudo: blkid: command not found\nblkid-exit=1", "", false},
	} {
		fs, err := parseBlkid(tc.out)
		if fs != tc.fs || (err == nil) != tc.ok {
			t.Errorf("%q: got %q, %v", tc.out, fs, err)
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
