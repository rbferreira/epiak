// Copyright The Epiak Authors
// SPDX-License-Identifier: Apache-2.0

package actions

import (
	"slices"
	"strings"
	"sync"
	"testing"
)

func every(Action) bool { return true }

func names(as []Action) []string {
	out := make([]string, len(as))
	for i, a := range as {
		out[i] = a.Name
	}
	return out
}

// TestFind: what people type, in both languages and with their typos in accents, finds the action
// among the first five.
func TestFind(t *testing.T) {
	for words, want := range map[string]string{
		"reescrever rascunho com IA":                "POST /knowledge/{id}/rewrite",
		"aceitar a reescrita da nota":               "POST /knowledge/{id}/rewrite/accept",
		"confirmar rascunho de conhecimento":        "POST /knowledge/{id}/confirm",
		"fila de revisão listar rascunhos":          "GET /knowledge",
		"colocar host em manutencao":                "POST /maintenance",
		"encerrar a manutenção":                     "PATCH /maintenance/{id}",
		"mudar o limite de um host":                 "PUT /thresholds/{id}/hosts/{name}",
		"mudar intervalo da checagem":               "PATCH /checks/{id}",
		"criar canal de notificacao webhook":        "POST /channels",
		"página de status adicionar item":           "PATCH /status-pages/{id}",
		"cor do rótulo":                             "PUT /label-colors",
		"criar usuario":                             "POST /users",
		"renomear painel":                           "PATCH /panels/{id}",
		"assumir incidente":                         "POST /incidents/{id}/ack",
		"marcar contêiner como esperado":            "PATCH /hosts/{name}/containers/{container}",
		"host sob demanda":                          "PATCH /hosts/{name}",
		"qual disco vai encher primeiro":            "GET /forecasts",
		"desativar vários hosts de uma vez":         "POST /bulk",
		"apagar host":                               "DELETE /hosts/{name}",
		"fazer um backup agora":                     "POST /backups",
		"testar canal de notificação":               "POST /channels/{id}/test",
		"rewrite a draft with AI":                   "POST /knowledge/{id}/rewrite",
		"put a host in maintenance":                 "POST /maintenance",
		"change the interval of a check":            "PATCH /checks/{id}",
		"who is taking care of this incident, take": "POST /incidents/{id}/ack",
		"delete a user":                             "DELETE /users/{id}",
		"list API tokens":                           "GET /tokens",
	} {
		if got := names(Find(words, every, 5)); !slices.Contains(got, want) {
			t.Errorf("%q: %s is not in %v", words, want, got)
		}
	}
}

// TestFindUpdates: OS security update questions rank host health above epiak-agent updates, while
// questions about the agent itself still find GET /agent-updates first.
func TestFindUpdates(t *testing.T) {
	all := len(All()) + len(Pairs())
	for _, q := range []string{
		"verifica as atualizações de segurança pendentes",
		"pending security updates",
	} {
		t.Run("system/"+q, func(t *testing.T) {
			got := names(Find(q, every, all))
			health := slices.Index(got, "GET /hosts/{name}/health")
			agent := slices.Index(got, "GET /agent-updates")
			if health < 0 {
				t.Fatalf("%q: GET /hosts/{name}/health not found in %v", q, got)
			}
			if agent >= 0 && health >= agent {
				t.Errorf("%q: GET /hosts/{name}/health at %d is not above GET /agent-updates at %d (top: %v)", q, health, agent, got[:min(10, len(got))])
			}
		})
	}
	for _, q := range []string{
		"o agente está atualizado?",
		"agent updates",
	} {
		t.Run("agent/"+q, func(t *testing.T) {
			got := names(Find(q, every, 5))
			if len(got) == 0 || got[0] != "GET /agent-updates" {
				t.Errorf("%q: got %v, want GET /agent-updates first", q, got)
			}
		})
	}
}

// TestFindTogether: conversations search at the same time (run with -race).
func TestFindTogether(t *testing.T) {
	want := names(Find("colocar host em manutenção", every, 8))
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			for range 50 {
				if got := names(Find("colocar host em manutenção", every, 8)); !slices.Equal(got, want) {
					t.Errorf("%v, want %v", got, want)
					return
				}
			}
		})
	}
	wg.Wait()
}

func TestFindBounds(t *testing.T) {
	if got := Find("host", every, 8); len(got) != 8 {
		t.Errorf("a common word: %d actions, want the 8 asked for", len(got))
	}
	for _, words := range []string{"", "   ", "?!", "xyzzy plugh"} {
		if got := Find(words, every, 8); len(got) != 0 {
			t.Errorf("%q found %v", words, names(got))
		}
	}
	reads := func(a Action) bool { return a.Risk == Read }
	for _, a := range Find("apagar host", reads, 8) {
		if a.Risk != Read {
			t.Errorf("%s was not allowed", a.Name)
		}
	}
	// The same question always has the same answer, and accents and capitals do not matter.
	a, b := names(Find("MANUTENÇÃO do Host", every, 8)), names(Find("manutencao do host", every, 8))
	if len(a) == 0 || !slices.Equal(a, b) {
		t.Errorf("accents change the answer: %v, %v", a, b)
	}
	for range 5 {
		if c := names(Find("manutencao do host", every, 8)); !slices.Equal(b, c) {
			t.Fatalf("the order is not stable: %v, %v", b, c)
		}
	}
}

func TestFindIsQuick(t *testing.T) {
	long := strings.Repeat("manutenção do host web1 ", 400)
	if n := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			Find(long, every, 8)
		}
	}).NsPerOp(); n > 20_000_000 {
		t.Errorf("a long question takes %d ms", n/1_000_000)
	}
}
