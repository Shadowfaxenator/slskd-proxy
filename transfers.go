package main

import (
	"context"
	"fmt"
	"log"
	"strconv"
	"strings"
)

func transferChecks() []string {
	var checks []string
	for _, direction := range []string{"uploads", "downloads"} {
		key := "WAIT_FOR_" + strings.ToUpper(direction)
		enabled, err := strconv.ParseBool(env(key, "true"))
		if err != nil {
			log.Fatalf("%s must be true or false", key)
		}
		if enabled {
			checks = append(checks, direction)
		}
	}
	return checks
}

// Decode only the fields needed to decide whether disconnecting is safe.
type transferUser struct {
	Directories []struct {
		Files []struct{ State string }
	}
}

func (g *gate) transferring(ctx context.Context, direction string) (bool, error) {
	endpoint := strings.TrimSuffix(g.endpoint, "/server") + "/transfers/" + direction
	var users []transferUser
	if err := g.call(ctx, "GET", endpoint, &users); err != nil {
		return false, err
	}
	if users == nil {
		return false, fmt.Errorf("missing transfer list")
	}
	for _, user := range users {
		if user.Directories == nil {
			return false, fmt.Errorf("missing directories")
		}
		for _, dir := range user.Directories {
			if dir.Files == nil {
				return false, fmt.Errorf("missing files")
			}
			for _, file := range dir.Files {
				// slskd encodes flags as e.g. "Queued, Remotely".
				state, _, _ := strings.Cut(file.State, ",")
				switch strings.TrimSpace(state) {
				case "Initializing", "InProgress":
					return true, nil
				case "Requested", "Queued", "Completed":
					continue
				default:
					return false, fmt.Errorf("unknown transfer state")
				}
			}
		}
	}
	return false, nil
}
