package remotebridge

import (
	"fmt"
	"strings"
)

func handleCLIHooksList(ec *ExecContext) (any, error) {
	if ec == nil || ec.Runtime == nil {
		return nil, fmt.Errorf("runtime unavailable")
	}
	items, err := ec.Runtime.ListCLIHooks(ec.Context)
	return map[string]any{"items": items}, err
}

func handleCLIHooksDetect(ec *ExecContext) (any, error) {
	if ec == nil || ec.Runtime == nil {
		return nil, fmt.Errorf("runtime unavailable")
	}
	items, err := ec.Runtime.DetectCLIHooks(ec.Context)
	return map[string]any{"items": items}, err
}

func handleCLIHookUpdate(ec *ExecContext) (any, error) {
	if ec == nil || ec.Runtime == nil {
		return nil, fmt.Errorf("runtime unavailable")
	}
	provider, _ := ec.Payload["provider"].(string)
	enabled, ok := ec.Payload["enabled"].(bool)
	if strings.TrimSpace(provider) == "" || !ok {
		return nil, fmt.Errorf("provider and enabled required")
	}
	return ec.Runtime.SetCLIHookEnabled(ec.Context, provider, enabled)
}

func handleCLIHookRepair(ec *ExecContext) (any, error) {
	if ec == nil || ec.Runtime == nil {
		return nil, fmt.Errorf("runtime unavailable")
	}
	provider, _ := ec.Payload["provider"].(string)
	if strings.TrimSpace(provider) == "" {
		return nil, fmt.Errorf("provider required")
	}
	return ec.Runtime.RepairCLIHook(ec.Context, provider)
}
