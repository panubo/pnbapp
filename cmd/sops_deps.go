package cmd

import (
	"context"
	"strings"

	"github.com/panubo/pnbapp/pkg/helm"
)

// argsNeedSops reports whether helm arguments contain a secrets:// reference,
// which is how pnbapp passes SOPS-encrypted values to helm-secrets.
func argsNeedSops(args []string) bool {
	for _, arg := range args {
		if strings.HasPrefix(arg, "secrets://") {
			return true
		}
	}
	return false
}

// verifySopsDeps verifies the SOPS dependencies only when they are actually
// needed. sops and the helm-secrets plugin are checked together because the
// plugin invokes the sops binary.
func verifySopsDeps(ctx context.Context, needed bool) error {
	if !needed {
		return nil
	}
	return helm.VerifySopsDependencies(ctx)
}
