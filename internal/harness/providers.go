package harness

func IDs() []string { return []string{"codex", "gemini", "dsh", "opencode"} }

func apiKeyOnly(id string) bool { return id == "dsh" || id == "opencode" }

func acpArgs(id string, turn bool) []string {
	switch id {
	case "dsh":
		return []string{"--profile", "acp"}
	case "opencode":
		return []string{"acp"}
	default:
		if turn {
			return []string{"--acp", "--approval-mode", "default"}
		}
		return []string{"--acp"}
	}
}

func providerEnv(id, secret string) []string {
	var env []string
	switch id {
	case "codex":
		env = append(env, "CODEX_HOME=/profile/.codex")
	case "gemini":
		return nil
	case "dsh":
		env = append(env, "DSH_HOME=/profile/.dsh")
	case "opencode":
		env = append(env, "OPENCODE_CONFIG=/policy/opencode.json", "OPENCODE_DISABLE_PROJECT_CONFIG=1", "OPENCODE_DISABLE_AUTOUPDATE=1", "OPENCODE_DISABLE_DEFAULT_PLUGINS=1")
	}
	if secret != "" {
		key := map[string]string{"codex": "OPENAI_API_KEY", "dsh": "DEEPSEEK_API_KEY", "opencode": "OPENROUTER_API_KEY"}[id]
		if key != "" {
			env = append(env, key+"="+secret)
		}
	}
	return env
}

const opencodePolicy = `{
  "model": "openrouter/deepseek/deepseek-v4-pro",
  "permissions": [
    {"action":"*","resource":"*","effect":"deny"},
    {"action":"read","resource":"*","effect":"allow"},
    {"action":"glob","resource":"*","effect":"allow"},
    {"action":"grep","resource":"*","effect":"allow"},
    {"action":"edit","resource":"*","effect":"ask"}
  ]
}`
