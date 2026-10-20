//go:build integration

package api

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestRelayDNSActivityCopiesRelayWebsitesOnce(t *testing.T) {
	f := newRelayFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE dns_logs(id bigserial PRIMARY KEY,device_id uuid NOT NULL,domain text NOT NULL,queried_at timestamptz NOT NULL DEFAULT now(),blocked boolean NOT NULL DEFAULT false,block_reason text,block_categories jsonb);
 CREATE TABLE dns_log_receipts(message_id text PRIMARY KEY,log_id bigint NOT NULL,device_id uuid NOT NULL,domain text NOT NULL,blocked boolean NOT NULL,queried_at timestamptz NOT NULL,block_reason text,block_categories jsonb,created_at timestamptz NOT NULL DEFAULT now())`)
	require.NoError(t, err)
	now := time.Now().UTC()
	minute := now.Truncate(time.Minute).Add(-2 * time.Minute)
	row := `INSERT INTO relay_activity(device_id,bucket_start,hostname,destination_ip,transport,decision,reason,first_seen,last_seen,connections,blocked,uploaded,downloaded,flow_milliseconds) VALUES($1,$2,$3,'','tcp',$4,$5,$6,$6,1,0,1,1,1)`
	for _, r := range []struct {
		bucket         time.Time
		host, decision string
		reason         string
	}{
		{minute, "www.youtube.com", "allow", "allow"},
		{minute.Add(time.Minute), "www.youtube.com", "allow", "allow"}, // same site a minute later
		{minute, "games.example.com", "deny", "manual"},
		{minute, "dns-seen.example.com", "allow", "allow"},
		{minute, "mask.icloud.com", "allow", "allow"},
		{minute.Add(-time.Hour), "old.example.com", "allow", "allow"},
	} {
		_, err = f.pool.Exec(f.ctx, row, f.device, r.bucket, r.host, r.decision, r.reason, r.bucket.Add(time.Second))
		require.NoError(t, err)
	}
	_, err = f.pool.Exec(f.ctx, `INSERT INTO relay_activity(device_id,bucket_start,hostname,destination_ip,transport,decision,reason,first_seen,last_seen,connections,blocked,uploaded,downloaded,flow_milliseconds) VALUES($1,$2,'','1.1.1.1','udp','allow','ip_only',$2,$2,1,0,1,1,1)`, f.device, minute)
	require.NoError(t, err)
	// DNS already logged this one, so Relay must not add a second row.
	_, err = f.pool.Exec(f.ctx, `INSERT INTO dns_logs(device_id,domain,queried_at) VALUES($1,'dns-seen.example.com',$2)`, f.device, minute.Add(-time.Minute))
	require.NoError(t, err)

	n, err := copyRelayDNSActivity(f.ctx, now)
	require.NoError(t, err)
	require.Equal(t, 2, n)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM dns_logs WHERE domain='www.youtube.com' AND NOT blocked`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM dns_logs WHERE domain='games.example.com' AND blocked AND block_reason='manual'`))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM dns_logs WHERE domain='dns-seen.example.com'`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM dns_logs WHERE domain IN ('mask.icloud.com','old.example.com','')`))
	require.Equal(t, 0, f.count(t, `SELECT count(*) FROM devices WHERE last_dns_at IS NOT NULL`))

	n, err = copyRelayDNSActivity(f.ctx, now.Add(20*time.Second))
	require.NoError(t, err)
	require.Equal(t, 0, n)
	require.Equal(t, 3, f.count(t, `SELECT count(*) FROM dns_logs`))
}

func TestInsertDnsLogWithMessageIDReportsNewLogs(t *testing.T) {
	f := newRelayFixture(t)
	_, err := f.pool.Exec(f.ctx, `CREATE TABLE dns_logs(id bigserial PRIMARY KEY,device_id uuid NOT NULL,domain text NOT NULL,queried_at timestamptz NOT NULL DEFAULT now(),blocked boolean NOT NULL DEFAULT false,block_reason text,block_categories jsonb);
 CREATE TABLE dns_log_receipts(message_id text PRIMARY KEY,log_id bigint NOT NULL,device_id uuid NOT NULL,domain text NOT NULL,blocked boolean NOT NULL,queried_at timestamptz NOT NULL,block_reason text,block_categories jsonb,created_at timestamptz NOT NULL DEFAULT now())`)
	require.NoError(t, err)
	at := time.Now().UTC().Truncate(time.Microsecond)
	id, stored, created, err := insertDnsLogWithMetadata(f.ctx, "m1", f.device, "example.com", false, at, "", nil)
	require.NoError(t, err)
	require.True(t, created)
	require.NotZero(t, id)
	require.True(t, stored.Equal(at))
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM dns_log_receipts r JOIN dns_logs l ON l.id=r.log_id WHERE r.message_id='m1'`))
	again, _, created, err := insertDnsLogWithMetadata(f.ctx, "m1", f.device, "example.com", false, at, "", nil)
	require.NoError(t, err)
	require.False(t, created)
	require.Equal(t, id, again)
	require.Equal(t, 1, f.count(t, `SELECT count(*) FROM dns_logs`))
}
