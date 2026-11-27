package service

import (
	"context"
	"log/slog"
	"runtime/debug"
)

// BuildAttrs describes this build for the startup log line: Go version,
// module version, and the VCS revision when the binary was built from a
// checkout. Docker builds exclude .git, so there the revision is simply
// absent.
func BuildAttrs() []slog.Attr {
	return buildAttrs(debug.ReadBuildInfo())
}

func buildAttrs(info *debug.BuildInfo, ok bool) []slog.Attr {
	if !ok || info == nil {
		return []slog.Attr{slog.String("version", "unknown")}
	}
	attrs := []slog.Attr{
		slog.String("version", info.Main.Version),
		slog.String("go_version", info.GoVersion),
	}
	for _, s := range info.Settings {
		switch s.Key {
		case "vcs.revision":
			attrs = append(attrs, slog.String("revision", s.Value))
		case "vcs.modified":
			attrs = append(attrs, slog.Bool("dirty", s.Value == "true"))
		}
	}
	return attrs
}

// LogStarting writes the one structured "starting" line every binary emits,
// with build info plus the caller's attributes.
func LogStarting(ctx context.Context, log *slog.Logger, extra ...slog.Attr) {
	log.LogAttrs(ctx, slog.LevelInfo, "starting", append(BuildAttrs(), extra...)...)
}
