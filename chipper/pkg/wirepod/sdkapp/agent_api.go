package sdkapp

import (
	"encoding/json"
	"net/http"
	"strings"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

func handleAgentPrompt(w http.ResponseWriter, r *http.Request) {
	var reqBody struct {
		Serial string `json:"serial"`
		Prompt string `json:"prompt"`
		Speak  *bool  `json:"speak"`
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		if err := json.NewDecoder(r.Body).Decode(&reqBody); err != nil {
			http.Error(w, "invalid json: "+err.Error(), http.StatusBadRequest)
			return
		}
	}
	if reqBody.Serial == "" {
		reqBody.Serial = r.FormValue("serial")
	}
	if reqBody.Serial == "" {
		info := vars.GetBotInfo()
		if len(info.Robots) > 0 {
			reqBody.Serial = info.Robots[0].Esn
		}
	}
	if reqBody.Prompt == "" {
		reqBody.Prompt = r.FormValue("prompt")
	}
	if strings.TrimSpace(reqBody.Prompt) == "" {
		http.Error(w, "missing prompt", http.StatusBadRequest)
		return
	}
	speak := true
	if reqBody.Speak != nil {
		speak = *reqBody.Speak
	} else if r.FormValue("speak") == "false" {
		speak = false
	}

	res, err := wirepod_ttr.RunAgentForRobot(r.Context(), nil, reqBody.Serial, reqBody.Prompt, true, speak)
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":  err.Error(),
			"result": res,
		})
		return
	}
	_ = json.NewEncoder(w).Encode(res)
}
