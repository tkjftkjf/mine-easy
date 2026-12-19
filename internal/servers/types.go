package servers

type Status = string

const (
	Running  Status = "Running"
	Starting Status = "Starting"
	Disabled Status = "Disabled"
	Failed   Status = "Failed"
	// Maintenance is reported while a backup, restore or delete operation runs.
	Maintenance Status = "Maintenance"
	// Deleting is reported from the start of Delete until the settings ConfigMap is gone; Error names the stuck step.
	Deleting Status = "Deleting"
)

type Server struct {
	PendingFiles []string `json:"pendingFiles,omitempty"`
	ID           string   `json:"id"`
	Status       Status   `json:"status"`
	Operation    string   `json:"operation,omitempty"`
	Config       Config   `json:"config"`
	Pending      *Config  `json:"pending,omitempty"`
	Error        string   `json:"error,omitempty"`
}

type Config struct {
	Name               string `json:"name"`
	Subdomain          string `json:"subdomain"`
	Type               string `json:"type"`
	Version            string `json:"version"`
	Mode               string `json:"mode"`
	Difficulty         string `json:"difficulty"`
	MaxPlayers         int    `json:"maxPlayers"`
	Seed               string `json:"seed"`
	PVP                bool   `json:"pvp"`
	Hardcore           bool   `json:"hardcore"`
	ViewDistance       int    `json:"viewDistance"`
	SimulationDistance int    `json:"simulationDistance"`
	SpawnProtection    int    `json:"spawnProtection"`
	AllowFlight        bool   `json:"allowFlight"`
	MOTD               string `json:"motd"`
	CPU                string `json:"cpu"`
	Heap               string `json:"heap"`
	Storage            string `json:"storage"`
	Mods               []Mod  `json:"mods"`
	// IconHash is the SHA-256 of the 64x64 PNG icon; the icon itself is managed only through the icon API.
	IconHash string `json:"iconHash,omitempty"`
}

// Mod is a Modrinth Fabric mod pinned to one version; Pinned mods are not updated.
type Mod struct {
	ProjectID     string `json:"projectId"`
	VersionID     string `json:"versionId"`
	Title         string `json:"title"`
	VersionNumber string `json:"versionNumber"`
	Pinned        bool   `json:"pinned"`
}
