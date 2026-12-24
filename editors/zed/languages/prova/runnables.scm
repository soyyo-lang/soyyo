; O botão aparece em cada cenário e em suite, que roda o arquivo inteiro.
((scenario "scenario" @run) (#set! tag prova-scenario))
((suite "suite" @run) (#set! tag prova-file))
