// Package onlinesource implements script-backed online sources: read-only
// catalogs that are resolved while browsing instead of being downloaded and
// ingested up front.
//
// A source is a single Python file that speaks the `source.v1` protocol. The
// Go side owns process execution, request timeouts and media relaying; it never
// trusts a script with credentials beyond the configuration an administrator
// typed into the source definition.
package onlinesource

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ProtocolV1 is the only online-source protocol understood by this build.
const ProtocolV1 = "source.v1"

const CookieCredential = "cookie"

const (
	maxNameRunes       = 80
	metadataScanLines  = 200
	DefaultTimeout     = 20 * time.Second
	MaxTimeout         = 120 * time.Second
	defaultPythonPath  = "python3"
	maxManifestBytes   = 4 << 20
	sessionTTL         = 30 * time.Minute
	sessionSweepPeriod = 5 * time.Minute
	maxPlaySessions    = 512
)

// Metadata mirrors the constants a source script declares at module level.
type Metadata struct {
	Name        string
	Protocol    string
	Credentials string
}

var (
	namePattern        = regexp.MustCompile(`(?m)^\s*SOURCE_NAME\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	protocolPattern    = regexp.MustCompile(`(?m)^\s*SOURCE_PROTOCOL\s*=\s*(?:"([^"]*)"|'([^']*)')`)
	credentialsPattern = regexp.MustCompile(`(?m)^\s*SOURCE_CREDENTIALS\s*=\s*(?:"([^"]*)"|'([^']*)')`)
)

// ReadMetadata extracts the declared name and protocol from a source script.
func ReadMetadata(scriptPath string) (Metadata, error) {
	scriptPath = strings.TrimSpace(scriptPath)
	if scriptPath == "" {
		return Metadata{}, errors.New("在线源脚本路径为空")
	}
	if ext := strings.ToLower(filepath.Ext(scriptPath)); ext != ".py" {
		return Metadata{}, fmt.Errorf("在线源脚本必须是 .py 文件，收到 %q", ext)
	}
	data, err := os.ReadFile(scriptPath)
	if err != nil {
		return Metadata{}, fmt.Errorf("读取在线源脚本失败: %w", err)
	}
	return ExtractMetadata(string(data))
}

// ExtractMetadata parses SOURCE_NAME / SOURCE_PROTOCOL out of script text.
func ExtractMetadata(source string) (Metadata, error) {
	lines := strings.Split(source, "\n")
	if len(lines) > metadataScanLines {
		lines = lines[:metadataScanLines]
	}
	preamble := strings.Join(lines, "\n")

	nameMatch := namePattern.FindStringSubmatch(preamble)
	if nameMatch == nil {
		return Metadata{}, errors.New(`脚本缺少 SOURCE_NAME，例如 SOURCE_NAME = "示例源"`)
	}
	name := firstNonEmpty(nameMatch[1], nameMatch[2])
	name = strings.TrimSpace(name)
	if name == "" {
		return Metadata{}, errors.New("SOURCE_NAME 不能为空")
	}
	if len([]rune(name)) > maxNameRunes {
		return Metadata{}, fmt.Errorf("SOURCE_NAME 不能超过 %d 个字符", maxNameRunes)
	}

	protocolMatch := protocolPattern.FindStringSubmatch(preamble)
	if protocolMatch == nil {
		return Metadata{}, fmt.Errorf(`脚本缺少 SOURCE_PROTOCOL，必须为 "%s"`, ProtocolV1)
	}
	protocol := strings.TrimSpace(firstNonEmpty(protocolMatch[1], protocolMatch[2]))
	if protocol != ProtocolV1 {
		return Metadata{}, fmt.Errorf("不支持的 SOURCE_PROTOCOL %q，目前只支持 %q", protocol, ProtocolV1)
	}
	credentials := ""
	if credentialsMatch := credentialsPattern.FindStringSubmatch(preamble); credentialsMatch != nil {
		credentials = strings.TrimSpace(firstNonEmpty(credentialsMatch[1], credentialsMatch[2]))
		if credentials != CookieCredential {
			return Metadata{}, fmt.Errorf("不支持的 SOURCE_CREDENTIALS %q", credentials)
		}
	}
	return Metadata{Name: name, Protocol: protocol, Credentials: credentials}, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// marshalConfig encodes an administrator-provided YAML mapping into the JSON
// document a source script receives.
func marshalConfig(values map[string]any) (string, error) {
	encoded, err := json.Marshal(values)
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

// Definition is one configured online source. Definitions come from the YAML
// configuration file; the script itself supplies the display name unless an
// administrator overrode it.
type Definition struct {
	ID          string
	Name        string
	ScriptPath  string
	PythonPath  string
	ProxyURL    string
	Timeout     time.Duration
	Config      string
	Credentials string
}

// ConfigDefinition is the YAML shape of a configured source.
type ConfigDefinition struct {
	ID             string         `yaml:"id"`
	Name           string         `yaml:"name"`
	Script         string         `yaml:"script"`
	SourceURL      string         `yaml:"source_url,omitempty"`
	Enabled        *bool          `yaml:"enabled,omitempty"`
	PythonPath     string         `yaml:"python_path,omitempty"`
	ProxyURL       string         `yaml:"proxy_url,omitempty"`
	TimeoutSeconds int            `yaml:"timeout_seconds,omitempty"`
	Config         map[string]any `yaml:"config,omitempty"`
}

// Normalize validates one YAML definition and resolves it into a runnable
// Definition. baseDir anchors relative script paths so a source keeps working
// when the process working directory changes.
func (c ConfigDefinition) Normalize(baseDir string) (Definition, error) {
	def := Definition{}
	id := strings.TrimSpace(c.ID)
	if id == "" {
		return def, errors.New("在线源缺少 id")
	}
	if !validSourceID(id) {
		return def, fmt.Errorf("在线源 id %q 只能包含字母、数字、下划线和连字符", id)
	}
	if c.Enabled != nil && !*c.Enabled {
		return def, errDisabledSource
	}

	scriptPath := strings.TrimSpace(c.Script)
	if scriptPath == "" {
		return def, fmt.Errorf("在线源 %q 缺少 script", id)
	}
	if !filepath.IsAbs(scriptPath) && baseDir != "" {
		scriptPath = filepath.Join(baseDir, scriptPath)
	}
	scriptPath, err := filepath.Abs(filepath.Clean(scriptPath))
	if err != nil {
		return def, fmt.Errorf("解析在线源 %q 的脚本路径失败: %w", id, err)
	}

	metadata, err := ReadMetadata(scriptPath)
	if err != nil {
		return def, err
	}

	timeout := DefaultTimeout
	if c.TimeoutSeconds > 0 {
		timeout = time.Duration(c.TimeoutSeconds) * time.Second
		if timeout > MaxTimeout {
			timeout = MaxTimeout
		}
	}

	name := strings.TrimSpace(c.Name)
	if name == "" {
		name = metadata.Name
	}
	if len([]rune(name)) > maxNameRunes {
		return def, fmt.Errorf("在线源名称不能超过 %d 个字符", maxNameRunes)
	}

	def = Definition{
		ID:          id,
		Name:        name,
		ScriptPath:  scriptPath,
		PythonPath:  strings.TrimSpace(c.PythonPath),
		ProxyURL:    strings.TrimSpace(c.ProxyURL),
		Timeout:     timeout,
		Config:      "{}",
		Credentials: metadata.Credentials,
	}
	if len(c.Config) > 0 {
		encoded, err := marshalConfig(c.Config)
		if err != nil {
			return Definition{}, fmt.Errorf("在线源 %q 的 config 无法序列化: %w", id, err)
		}
		def.Config = encoded
	}
	return def, nil
}

// errDisabledSource signals that a definition parsed correctly but must not be
// mounted. Registry construction filters these out without failing startup.
var errDisabledSource = errors.New("在线源已禁用")

// ErrDisabled reports whether err came from a disabled definition.
func ErrDisabled(err error) bool {
	return errors.Is(err, errDisabledSource)
}

func validSourceID(id string) bool {
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z':
		case r >= 'A' && r <= 'Z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// SessionID returns a safe unique identifier for one resolved play session.
func sessionKey(sourceID string, seq uint64) string {
	return sourceID + "-" + strconv.FormatUint(seq, 36)
}
