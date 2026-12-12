package cli

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/slipramp/slipramp/internal/api"
)

func (a App) newTargetOutputsCommand(exitCode *int) *cobra.Command {
	options := targetRecordOptions{}
	command := &cobra.Command{
		Use:   "outputs TARGET_ID",
		Short: "Inspect the current Target outputs",
		Args:  cobra.ExactArgs(1),
		Run: func(_ *cobra.Command, arguments []string) {
			*exitCode = a.runTargetOutputs(options, arguments[0])
		},
	}
	flags := command.Flags()
	flags.StringVar(&options.serverURL, "server", "", "Slipramp Server URL (default: SLIPRAMP_URL)")
	flags.StringVar(&options.format, "format", "text", "output format: text or json")
	return command
}

func (a App) runTargetOutputs(options targetRecordOptions, identity string) int {
	if err := validateRemoteFormat(options.format); err != nil {
		return a.invocationError(err.Error())
	}
	targetID, err := uuid.Parse(identity)
	if err != nil {
		return a.invocationError("Target ID must be a UUID")
	}
	client, err := a.remoteClient(options.serverURL)
	if err != nil {
		return a.invocationError(err.Error())
	}
	response, err := client.API.GetTargetOutputsWithResponse(a.commandContext(), targetID)
	if err != nil {
		return a.remoteError(client.NetworkError("get Target outputs", err))
	}
	if response.StatusCode() != http.StatusOK || response.JSON200 == nil {
		return a.remoteError(client.ResponseError("get Target outputs", response.StatusCode(), response.Body))
	}
	if options.format == "json" {
		err = renderRemoteJSON(a.Stdout, response.JSON200)
	} else {
		_, err = fmt.Fprintln(a.Stdout, targetOutputsText(*response.JSON200))
	}
	if err != nil {
		return a.internalError("write Target outputs", err)
	}
	return ExitValid
}

func targetOutputsText(outputs api.TargetOutputs) string {
	p := outputs.Publication
	if p == nil {
		return "No published outputs."
	}
	lines := []string{fmt.Sprintf("Published by %s (Run %s, commit %s)", p.Action, p.RunID, p.Commit.Sha)}
	if len(outputs.Items) == 0 {
		lines = append(lines, "Empty output set.")
	}
	for _, item := range outputs.Items {
		value := string(item.Value)
		if item.Sensitive {
			value = "<sensitive>"
		}
		lines = append(lines, item.Key+" = "+value)
	}
	return strings.Join(lines, "\n")
}
