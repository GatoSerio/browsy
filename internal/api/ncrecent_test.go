package api

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The iOS app's Recent view (its query, copied from NCRecent.swift):
// files changed in the last 14 days, newest first, no folders.
const iosRecent = `        <?xml version="1.0"?>
        <d:searchrequest xmlns:d="DAV:" xmlns:oc="http://owncloud.org/ns" xmlns:nc="http://nextcloud.org/ns" xmlns:ns="http://nextcloud.org/ns">
        <d:basicsearch>
            <d:select>
                <d:prop>
                    <d:displayname/>
                    <d:getcontenttype/>
                    <d:resourcetype/>
                    <d:getcontentlength/>
                    <d:getlastmodified/>
                    <d:getetag/>
                    <d:quota-used-bytes/>
                    <d:quota-available-bytes/>
                    <permissions xmlns="http://owncloud.org/ns"/>
                    <id xmlns="http://owncloud.org/ns"/>
                    <fileid xmlns="http://owncloud.org/ns"/>
                    <size xmlns="http://owncloud.org/ns"/>
                    <favorite xmlns="http://owncloud.org/ns"/>
                    <creation_time xmlns="http://nextcloud.org/ns"/>
                    <upload_time xmlns="http://nextcloud.org/ns"/>
                    <is-encrypted xmlns="http://nextcloud.org/ns"/>
                    <mount-type xmlns="http://nextcloud.org/ns"/>
                    <owner-id xmlns="http://owncloud.org/ns"/>
                    <owner-display-name xmlns="http://owncloud.org/ns"/>
                    <comments-unread xmlns="http://owncloud.org/ns"/>
                    <has-preview xmlns="http://nextcloud.org/ns"/>
                    <trashbin-filename xmlns="http://nextcloud.org/ns"/>
                    <trashbin-original-location xmlns="http://nextcloud.org/ns"/>
                    <trashbin-deletion-time xmlns="http://nextcloud.org/ns"/>
                </d:prop>
            </d:select>
        <d:from>
            <d:scope>
                <d:href>%s</d:href>
                <d:depth>infinity</d:depth>
            </d:scope>
        </d:from>
        <d:where>
            <d:and>
                <d:or>
                    <d:not>
                        <d:eq>
                            <d:prop>
                                <d:getcontenttype/>
                            </d:prop>
                            <d:literal>httpd/unix-directory</d:literal>
                        </d:eq>
                    </d:not>
                    <d:eq>
                        <d:prop>
                            <oc:size/>
                        </d:prop>
                        <d:literal>0</d:literal>
                    </d:eq>
                </d:or>
                <d:gt>
                    <d:prop>
                        <d:getlastmodified/>
                    </d:prop>
                    <d:literal>%s</d:literal>
                </d:gt>
            </d:and>
        </d:where>
        <d:orderby>
            <d:order>
                <d:prop>
                    <d:getlastmodified/>
                </d:prop>
                <d:descending/>
            </d:order>
        </d:orderby>
        <d:limit>
            <d:nresults>100</d:nresults>
            <ns:firstresult>0</ns:firstresult>
        </d:limit>
        </d:basicsearch>
        </d:searchrequest>
`

func TestNextcloudRecent(t *testing.T) {
	e, _, nc := ncEnv(t)
	old := time.Now().Add(-30 * 24 * time.Hour)
	for name, age := range map[string]time.Duration{"Trip/new.jpg": time.Hour, "Trip/newer.txt": time.Minute, "old.txt": 0} {
		p := filepath.Join(e.disks, "media", name)
		writeFile(t, p, []byte("x"))
		when := time.Now().Add(-age)
		if age == 0 {
			when = old
		}
		os.Chtimes(p, when, when)
	}
	os.Chtimes(filepath.Join(e.disks, "media", "Trip"), time.Now(), time.Now())
	srvOf(e).Index.ScanDisk(context.Background(), "media")
	since := time.Now().Add(-14 * 24 * time.Hour).Unix()
	code, out := nc("SEARCH", "/remote.php/dav/", fmt.Sprintf(iosRecent, "/files/paulo", fmt.Sprint(since)), "Content-Type", "text/xml")
	if code != 207 {
		t.Fatalf("SEARCH = %d %s", code, out)
	}
	newer, newOne := strings.Index(out, "newer.txt"), strings.Index(out, "new.jpg")
	if newer < 0 || newOne < 0 || newer > newOne || strings.Contains(out, "old.txt") || strings.Contains(out, "/Trip/</d:href>") {
		t.Fatalf("recent = %s", out)
	}
}
