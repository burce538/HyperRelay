package protocol

const (
	MsgTypeTerminal     MsgType = "terminal"
	MsgTypeNodeUpdate   MsgType = "node_update"
	MsgTypeUpdateReport MsgType = "node_update_report"

	MaxTerminalFrame = 4096
	MaxNodeRelease   = 128 << 20
)

type NodeMaintenance struct {
	Terminal bool   `json:"terminal,omitempty"`
	Update   bool   `json:"update,omitempty"`
	Arch     string `json:"arch,omitempty"`
	Build    string `json:"build,omitempty"`
}

type TerminalFrame struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	Data []byte `json:"data,omitempty"`
}

type NodeUpdateRequest struct {
	ID     string `json:"id"`
	SHA256 string `json:"sha256"`
}

type NodeUpdateReport struct {
	ID    string `json:"id"`
	State string `json:"state"`
	Error string `json:"error,omitempty"`
}

// NodeReleaseName is shared by the current signed release packages and Node.
func NodeReleaseName(arch string) string {
	switch arch {
	case "amd64", "arm64":
		return "node_linux_" + arch
	default:
		return ""
	}
}
