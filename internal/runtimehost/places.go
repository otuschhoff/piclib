package runtimehost

import (
	"net/http"
	"net/url"

	"github.com/otuschhoff/piclib/internal/catalog"
)

type PlaceChoicesDTO struct {
	Countries []string `json:"countries"`
	Cities    []string `json:"cities"`
	Places    []string `json:"places"`
}

func (l *listener) placeChoicesRequest(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		problem(w, 400, "Malformed places query")
		return
	}
	for key, values := range query {
		if (key != "country" && key != "city") || len(values) != 1 {
			problem(w, 400, "Unsupported or repeated places parameter")
			return
		}
	}
	filter := catalog.PlaceFilter{Country: query.Get("country"), City: query.Get("city")}
	if err := filter.Validate(); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if l.host.store == nil {
		problem(w, 503, "Production browsing unavailable")
		return
	}
	choices, err := l.host.store.PlaceChoices(r.Context(), filter)
	if err != nil {
		l.catalogProblem(w, err)
		return
	}
	reply(w, 200, PlaceChoicesDTO{Countries: choices.Countries, Cities: choices.Cities, Places: choices.Places})
}
