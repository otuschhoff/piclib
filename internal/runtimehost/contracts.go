package runtimehost

//go:generate go run ./gentypes

type BrowserStatus struct {
	Running     bool   `json:"running"`
	URL         string `json:"url"`
	Listen      string `json:"listen"`
	Connections int64  `json:"connections"`
	Error       string `json:"error"`
	AccessFile  string `json:"accessFile"`
}

type State struct {
	Revision       int64         `json:"revision"`
	Checks         int64         `json:"checks"`
	Browser        BrowserStatus `json:"browser"`
	CloseRequested bool          `json:"closeRequested"`
}

type Session struct {
	Role      string `json:"role"`
	CSRF      string `json:"csrf"`
	Smoke     bool   `json:"smoke"`
	ExpiresAt string `json:"expiresAt"`
}

type Access struct {
	URL  string `json:"url"`
	Code string `json:"code"`
}
