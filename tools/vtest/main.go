// Command vtest makes the databases for a test of a virtual player on one
// machine: players A, B, C, ... that know each other by address only (for
// -multicast=false), play the same music folder, and are all members of
// one virtual player, "Party". The ids sort like the names, so A leads.
//
//	vtest DIR MUSIC [N] [FIRSTPORT]
//
// makes DIR/A.db ... on ports FIRSTPORT, FIRSTPORT+1, ... (default 3 players
// from 47101). Start each one with
//
//	multiplayer -db DIR/A.db -listen :47101 -multicast=false -record DIR/A.wav
package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"multiplayer/internal/db"
)

// vpID is the test virtual player's id.
const vpID = "7e57a1000001"

type member struct {
	ID        string  `json:"id"`
	Gain      float64 `json:"gain"`
	LatencyMs int     `json:"latencyMs"`
}

func main() {
	if len(os.Args) < 3 {
		fmt.Fprintln(os.Stderr, "usage: vtest DIR MUSIC [N] [FIRSTPORT]")
		os.Exit(2)
	}
	dir, music := os.Args[1], os.Args[2]
	n, port := 3, 47101
	if len(os.Args) > 3 {
		n, _ = strconv.Atoi(os.Args[3])
	}
	if len(os.Args) > 4 {
		port, _ = strconv.Atoi(os.Args[4])
	}
	music, err := filepath.Abs(music)
	check(err)
	check(os.MkdirAll(dir, 0o755))

	var members []member
	for i := range n {
		members = append(members, member{ID: id(i), Gain: 1})
	}
	def, _ := json.Marshal(map[string]any{"name": "Party", "members": members})
	for i := range n {
		name := string(rune('A' + i))
		path := filepath.Join(dir, name+".db")
		for _, ext := range []string{"", "-wal", "-shm"} {
			os.Remove(path + ext)
		}
		d, err := db.Open(path)
		check(err)
		check(d.SetSetting("instance_id", id(i)))
		check(d.SetName("Test-" + name))
		_, err = d.AddSource("file://"+music, "", "")
		check(err)
		var addrs []string
		for j := range n {
			if j != i {
				addrs = append(addrs, "127.0.0.1:"+strconv.Itoa(port+j))
			}
		}
		check(d.SetSettingList("peer_addrs", addrs))
		check(d.PutVirtual(db.VirtualRow{ID: vpID, Ver: 1, By: id(0), Def: string(def)}))
		d.Close()
		fmt.Printf("%s: id %s, port %d\n", path, id(i), port+i)
	}
	fmt.Println("virtual player Party:", vpID)
}

// id is player i's instance id: a0..., b0..., so they sort as A, B, C.
func id(i int) string {
	return string(rune('a'+i)) + strings.Repeat("0", 31)
}

func check(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
