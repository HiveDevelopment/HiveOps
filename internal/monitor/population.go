package monitor

import (
	"github.com/HiveSoftware/HiveOps/internal/database"
	"strconv"
)

func Population(state State) database.PopulationSample {
	v := database.PopulationSample{ObservedAt: state.CheckedAt * 1000, Status: state.Status}
	if state.Status != "online" {
		return v
	}
	number := func(key string) *int {
		n, err := strconv.Atoi(state.Info[key])
		if err != nil || n < 0 || n > 1024 {
			return nil
		}
		return &n
	}
	v.Clients = number("clients")
	v.Map = populationMap(state.Info["mapname"])
	v.Capacity = number("sv_maxclients")
	if v.Clients != nil && v.Capacity != nil && *v.Clients > *v.Capacity {
		v.Clients = nil
	}
	return v
}
func populationMap(name string) string {
	if len(name) == 0 || len(name) > 64 {
		return ""
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return ""
		}
	}
	return name
}
