package plugin

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/HiveSoftware/HiveOps/internal/chat"
	"github.com/HiveSoftware/HiveOps/internal/database"
	"github.com/HiveSoftware/HiveOps/internal/rcon"
)

// textCommands answers with a text that the owner wrote, such as !discord.
var textCommands = Definition{
	ID: "text-commands", Name: "Text commands", Version: "1.0", Author: "HiveSoftware",
	Text: "Your own chat commands that answer with a text, such as a link to your Discord server.",
	Fields: []Field{{
		Key: "commands", Label: "Commands", Kind: KindList, Default: []any{}, Max: 30,
		Help: "Players also need chat commands to be on for the server.",
		Fields: []Field{
			{Key: "name", Label: "Command", Kind: KindText, Default: "", Min: 1, Max: 24, Help: "Without the prefix, such as discord"},
			{Key: "answer", Label: "Answer", Kind: KindText, Default: "", Min: 1, Max: 120},
			{Key: "rank", Label: "Lowest rank", Kind: KindChoice, Default: "0", Options: ranks()},
		},
	}},
	Open: func(_ Host, settings json.RawMessage) (Instance, error) {
		var v struct {
			Commands []struct{ Name, Answer, Rank string }
		}
		if err := json.Unmarshal(settings, &v); err != nil {
			return Instance{}, err
		}
		result := Instance{}
		for _, item := range v.Commands {
			rank, err := strconv.Atoi(item.Rank)
			if err != nil {
				return Instance{}, err
			}
			if rcon.GameText(item.Answer, 200) != item.Answer {
				return Instance{}, Refuse("The answer of " + item.Name + " is too long, or has one of these characters that the game cannot show: ; \" \\ $ ` %")
			}
			result.Commands = append(result.Commands, chat.Extra{
				Name: strings.ToLower(item.Name), Rank: rank, Text: item.Answer, Broadcast: true,
				Run: func(_ context.Context, caller chat.Caller) error { return caller.Tell(item.Answer) },
			})
		}
		return result, nil
	},
}

func ranks() []Option {
	list := []Option{}
	for level := database.RankUser; level <= database.RankOwner; level++ {
		if name := database.RankNames[level]; name != "" {
			list = append(list, Option{strconv.Itoa(level), name})
		}
	}
	return list
}
