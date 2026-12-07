package main

import "regexp"

// What kind of field a .env key gets on the web UI's Settings page
// (envreport.go): a switch for the on/off keys, a choice for keys with a
// fixed set of values, a number field with its range, a URL field. Keys
// without an entry get a text field; secrets a password field. Validate
// checks the same values, so the page cannot save what the Env tab refuses.

type envChoice struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

type envInput struct {
	Type    string      `json:"type"` // switch | choice | number | url
	Choices []envChoice `json:"choices,omitempty"`
	Min     *int        `json:"min,omitempty"`
	Max     *int        `json:"max,omitempty"`
}

func choices(values ...string) []envChoice {
	out := make([]envChoice, len(values))
	for i, v := range values {
		out[i] = envChoice{Value: v}
	}
	return out
}

func intp(n int) *int { return &n }

// envSwitches: keys that are off or on; the first value is "off".
var envSwitches = map[string][2]string{
	"DOCKER_FOR_AGENTS":  {"off", "on"},
	"SPEECH_TO_TEXT":     {"off", "on"},
	"SPEECH_TO_TEXT_APP": {"off", "on"},
	"IOS_DEVICE":         {"off", "on"},
	"BROKER_OIDC_ONLY":   {"false", "true"},
}

// envChoices: keys with a fixed set of values (BROKER_BIND's come from this
// machine's interfaces, see envInputFor).
var envChoices = map[string][]envChoice{
	"AGENT_DISPLAY_MODE": {
		{"email", "Email address"}, {"localpart", "Email before the @"}, {"organization", "Organization"}, {"manual", "Set by hand"},
	},
	// whisper/Dockerfile knows these models and their checksums.
	"WHISPER_MODEL": {
		{"base", "base: fastest, least accurate"}, {"small", "small: about 3 s a message (default)"},
		{"medium-q5_0", "medium-q5_0"}, {"large-v3-turbo-q5_0", "large-v3-turbo-q5_0: accurate, about 20 s"},
		{"large-v3-turbo-q8_0", "large-v3-turbo-q8_0"},
	},
}

// envNumbers: number keys with a range; other keys whose .env.example
// default is a whole number get a number field from 0.
var envNumbers = map[string][2]int{
	agentCountKey:      {0, maxAgents},
	localAgentCountKey: {0, maxAgents},
	"BROKER_PORT":      {1, 65535},
	"WHISPER_THREADS":  {1, 64},
	"HOST_UID":         {0, 1 << 31},
	"HOST_GID":         {0, 1 << 31},
}

var wholeNumber = regexp.MustCompile(`^\d+$`)
var urlKey = regexp.MustCompile(`_URL$`)

// envInputFor is the field for key; nil means a text field.
func envInputFor(key, def string) *envInput {
	if isSecret(key) {
		return nil
	}
	if s, ok := envSwitches[key]; ok {
		return &envInput{Type: "switch", Choices: choices(s[0], s[1])}
	}
	if c, ok := envChoices[key]; ok {
		return &envInput{Type: "choice", Choices: c}
	}
	if key == "BROKER_BIND" {
		var c []envChoice
		for _, b := range bindChoices() {
			c = append(c, envChoice{Value: b.addr, Label: b.label})
		}
		return &envInput{Type: "choice", Choices: c}
	}
	if r, ok := envNumbers[key]; ok {
		return &envInput{Type: "number", Min: intp(r[0]), Max: intp(r[1])}
	}
	if wholeNumber.MatchString(def) {
		return &envInput{Type: "number", Min: intp(0)}
	}
	if urlKey.MatchString(key) {
		return &envInput{Type: "url"}
	}
	return nil
}

// choiceProblem: "" when value is one of key's fixed values (or key has none).
func choiceProblem(key, value string) string {
	var ok []string
	if s, has := envSwitches[key]; has {
		ok = s[:]
	} else if c, has := envChoices[key]; has {
		for _, x := range c {
			ok = append(ok, x.Value)
		}
	} else {
		return ""
	}
	for _, v := range ok {
		if v == value {
			return ""
		}
	}
	msg := ok[0]
	for _, v := range ok[1:] {
		msg += " | " + v
	}
	return msg
}
