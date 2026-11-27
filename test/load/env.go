//go:build load

package main

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// run executes a host command and returns its trimmed output.
func hostRun(ctx context.Context, dir, name string, args ...string) string {
	cmd := exec.CommandContext(ctx, name, args...) //nolint:gosec // fixed, read-only commands chosen by the harness
	cmd.Dir = dir
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return "unavailable: " + strings.TrimSpace(out.String())
	}
	return strings.TrimSpace(out.String())
}

// captureEnvironment writes what a skeptical reader needs to judge the numbers:
// the hardware, the Docker VM, the Postgres settings, the image digests, the git
// commit and the seeds.
func (h *harness) captureEnvironment(ctx context.Context, name string, env []string) error {
	dir := h.stack.dir
	rec := map[string]any{
		"captured_at": time.Now().UTC().Format(time.RFC3339),
		"host": map[string]string{
			"cpu":          hostRun(ctx, dir, "sysctl", "-n", "machdep.cpu.brand_string"),
			"cpus":         hostRun(ctx, dir, "sysctl", "-n", "hw.ncpu"),
			"memory_bytes": hostRun(ctx, dir, "sysctl", "-n", "hw.memsize"),
			"os":           hostRun(ctx, dir, "sw_vers", "-productVersion"),
			"load_average": hostRun(ctx, dir, "sysctl", "-n", "vm.loadavg"),
			"go":           hostRun(ctx, dir, "go", "version"),
		},
		"docker": map[string]string{
			"engine":          hostRun(ctx, dir, "docker", "version", "--format", "{{.Server.Version}}"),
			"compose":         hostRun(ctx, dir, "docker", "compose", "version", "--short"),
			"vm_cpus":         hostRun(ctx, dir, "docker", "info", "--format", "{{.NCPU}}"),
			"vm_memory_bytes": hostRun(ctx, dir, "docker", "info", "--format", "{{.MemTotal}}"),
			"vm_os":           hostRun(ctx, dir, "docker", "info", "--format", "{{.OperatingSystem}} {{.KernelVersion}} {{.Architecture}}"),
		},
		"git": map[string]string{
			"commit": hostRun(ctx, dir, "git", "rev-parse", "HEAD"),
			"branch": hostRun(ctx, dir, "git", "rev-parse", "--abbrev-ref", "HEAD"),
			"dirty":  hostRun(ctx, dir, "git", "status", "--porcelain", "--", "cmd", "internal", "Dockerfile", "docker-compose.yml", "web"),
		},
		"stack_env_overrides": env,
		"seeds": map[string]any{
			"crm_seed": 42, "crm_customers": 100000, "mock_fault_seed": 1,
			"consent_subset": "ordered by md5(customer_id || 'k42')",
			"harness":        "no random draws: the withdrawn subset and every order are deterministic given the data",
		},
	}

	images := map[string]string{}
	for _, img := range []string{"campaign-composer/app:dev", "campaign-composer/provider:dev", "campaign-composer/crm:dev", "campaign-composer/web:dev"} {
		images[img] = hostRun(ctx, dir, "docker", "image", "inspect", "--format", "{{.Id}} created {{.Created}}", img)
	}
	for _, img := range []string{"postgres:18-alpine", "nginx:1.27-alpine", "golang:1.27-bookworm", "gcr.io/distroless/static-debian12:nonroot"} {
		images[img] = hostRun(ctx, dir, "docker", "image", "inspect", "--format", "{{.Id}} digests {{.RepoDigests}}", img)
	}
	rec["images"] = images

	pg := map[string]string{}
	for _, name := range []string{"server_version", "shared_buffers", "max_connections", "synchronous_commit", "fsync", "full_page_writes", "wal_level",
		"checkpoint_timeout", "max_wal_size", "work_mem", "effective_cache_size", "random_page_cost", "shared_preload_libraries", "max_parallel_workers_per_gather"} {
		rows, err := h.stack.query(ctx, "postgres", "SHOW "+name)
		if err == nil && len(rows) == 1 {
			pg[name] = rows[0]
		}
	}
	rec["postgres"] = pg
	rec["postgres_note"] = "durable: fsync and synchronous_commit are on (unlike compose.test.yml); the Postgres runs inside the Docker VM on its virtual disk"

	rows, err := h.stack.query(ctx, "crm", "SELECT (SELECT count(*) FROM customers), (SELECT count(*) FROM customer_events), (SELECT count(*) FROM consents WHERE granted AND channel = 'sms'), (SELECT count(*) FROM consents WHERE granted AND channel = 'email')")
	if err == nil && len(rows) == 1 {
		rec["crm_seed_counts"] = fmt.Sprintf("customers, events, sms consents granted, email consents granted: %s", strings.ReplaceAll(rows[0], "\t", ", "))
	}
	// One file per stack the harness brought up, and the latest as environment.json.
	if err := writeJSON(h.out+"/environment-"+name+".json", rec); err != nil {
		return err
	}
	return writeJSON(h.out+"/environment.json", rec)
}
