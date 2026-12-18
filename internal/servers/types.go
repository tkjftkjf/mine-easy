package servers

type Status = string

const (
	Running  Status = "Running"
	Starting Status = "Starting"
	Disabled Status = "Disabled"
	Failed   Status = "Failed"
)

type Server struct {
	ID      string  `json:"id"`
	Status  Status  `json:"status"`
	Config  Config  `json:"config"`
	Pending *Config `json:"pending,omitempty"`
	Error   string  `json:"error,omitempty"`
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
}
