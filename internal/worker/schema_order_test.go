package worker

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSchemaTextKeepsTheSchemaAndPutsTheMessageFirst(t *testing.T) {
	for _, contract := range []OutputContract{
		OutputContractAssistantTurn, OutputContractAssistantPlanningTurn,
		OutputContractVisionPlan, OutputContractImplementationReview,
	} {
		text, err := OutputJSONSchemaText(contract)
		if err != nil {
			t.Fatalf("%s: %v", contract, err)
		}
		var got, want any
		if err := json.Unmarshal(text, &got); err != nil {
			t.Fatalf("%s: schema text is not JSON: %v", contract, err)
		}
		plain, _ := json.Marshal(OutputJSONSchema(contract))
		_ = json.Unmarshal(plain, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: ordered schema differs from the schema", contract)
		}
	}
	text, _ := OutputJSONSchemaText(OutputContractAssistantTurn)
	properties := string(text)[strings.Index(string(text), `"properties":{`):]
	if !strings.HasPrefix(properties, `"properties":{"message":`) {
		t.Fatalf("message is not the first property: %.80s", properties)
	}
	if strings.Index(properties, `"actions":`) < strings.Index(properties, `"show":`) {
		t.Fatal("actions are written before what the globe shows")
	}
	if text, err := OutputJSONSchemaText("unknown"); text != nil || err != nil {
		t.Fatalf("unknown contract gave %s, %v", text, err)
	}
}
