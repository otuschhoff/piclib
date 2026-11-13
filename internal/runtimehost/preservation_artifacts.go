package runtimehost

import (
	"net/http"
)

type PreservationArtifactsDTO struct {
	Backups []string `json:"backups"`
	Exports []string `json:"exports"`
}
type PreservationDeleteCommand struct {
	Kind      string `json:"kind"`
	ID        string `json:"id"`
	Confirmed bool   `json:"confirmed"`
}

func (l *listener) preservationArtifacts(w http.ResponseWriter, r *http.Request, route string) {
	service := l.host.preservationService()
	if route == "artifacts" && r.Method == "GET" && r.URL.RawQuery == "" {
		out, err := service.Artifacts()
		if err != nil {
			l.portableProblem(w, err)
			return
		}
		reply(w, 200, PreservationArtifactsDTO{out.Backups, out.Exports})
		return
	}
	if route == "delete" && r.Method == "POST" && r.URL.RawQuery == "" {
		var in PreservationDeleteCommand
		if !decode(w, r, &in) {
			return
		}
		if err := service.DeleteArtifact(r.Context(), in.Kind, in.ID, in.Confirmed); err != nil {
			l.portableProblem(w, err)
			return
		}
		reply(w, 200, OK{true})
		return
	}
	problem(w, 404, "Preservation artifact route not found")
}
