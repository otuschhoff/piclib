package testutil

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/otuschhoff/piclib/internal/runtimehost"
)

func RebuildStatistics(t testing.TB, client *RuntimeClient) runtimehost.StatisticsDTO {
	t.Helper()
	response := client.Request(t, "POST", "/api/v1/statistics/rebuild", `{"confirmed":true}`, 202)
	var receipt runtimehost.StatisticsRebuildDTO
	if err := json.NewDecoder(response.Body).Decode(&receipt); err != nil {
		t.Fatal(err)
	}
	if err := response.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if receipt.JobID == "" {
		t.Fatal("statistics rebuild omitted its durable job identifier")
	}
	deadline := time.Now().Add(15 * time.Second)
	for {
		response = client.Request(t, "GET", "/api/v1/statistics", "", 200)
		var data runtimehost.StatisticsDTO
		if err := json.NewDecoder(response.Body).Decode(&data); err != nil {
			t.Fatal(err)
		}
		if err := response.Body.Close(); err != nil {
			t.Fatal(err)
		}
		if !data.Rebuilding && data.Error != "" {
			t.Fatalf("statistics rebuild failed: %s", data.Error)
		}
		if data.Ready && !data.Stale && !data.Rebuilding {
			return data
		}
		if time.Now().After(deadline) {
			t.Fatal("bounded statistics rebuild did not publish complete current totals")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
