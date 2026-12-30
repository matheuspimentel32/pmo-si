# F13: formato da tela de login (2026-12-30)

**G1 aprovado pelo dono em 2026-12-30**, com D1 = A. **Código completo e G4 aprovado pelo dono em 2026-12-30.** Pedido do dono em 2026-12-30, com a tela de login do PCT como exemplo: "A identidade visual deve ser mantida, mas quero que tenha os campos de usuário e senha e o de entrar com Microsoft nesse formato." Zona proibida: tela de login. Sem migração, sem biblioteca nova e sem mudança em quem consegue entrar.

## Entrega única
| Parte | Hoje | Depois |
| --- | --- | --- |
| Título "Entrar" | Dentro do cartão | Acima do cartão |
| Primeiro campo | "E-mail" | "Usuário"; continua recebendo o e-mail |
| Botão "Entrar" | Largura do texto | Largura do cartão |
| Microsoft | Só com o login da Microsoft ligado, acima dos campos | Sempre visível, abaixo dos campos, separado por "ou" |
| "Ambiente de teste com dados sintéticos." | Dentro do cartão | Retirado (mudança do dono, abaixo) |

Ficam como estão: barra azul, logo, bandeiras, cores, fontes e as regras da marca Microsoft no botão. Arquivos: `login.html`, `app.css`, `handlers_auth.go` (só o que a tela mostra) e os dois dicionários.

## Decisão do dono
- **D1. Com o login da Microsoft ligado**, só a conta root entra com senha (regra da F5.1, que não muda). A (recomendada): mesmo formato, com uma linha curta avisando que usuário e senha são só da conta de emergência. B: a Microsoft fica em destaque e os campos continuam recolhidos em "Conta de emergência", como hoje.

## Mudança do dono depois do G1 (2026-12-30)
"Tire a mensagem que usuário e senha são só para contas de emergência e de que é um ambiente de testes da tela de login." As duas frases saíram; isso substitui a linha de aviso da D1. O formato aprovado fica. Com o login da Microsoft ligado, a senha continua valendo só para a conta root, e quem tentar com outra conta vê a mensagem genérica de erro.

A conta de emergência só é citada em um caso: login da Microsoft ligado, mas com o cadastro incompleto. Aí ninguém mais entra, e o aviso diz como corrigir.

## Suposições
- S1. O pedido **desfaz a 11.11 da F11**, que escondia o botão. Com o login da Microsoft desligado ou não configurado, clicar no botão volta ao login com um aviso. Os avisos dizem "Use usuário e senha".
- S2. "Usuário" é só o nome do campo. O login continua pelo e-mail; aceitar outro identificador mudaria a autenticação.
- S3. A mensagem de erro continua genérica, e os avisos aparecem dentro do cartão, acima dos campos.
- S4. A tela de confirmar a identidade não muda.

## Testes
Teste da tela em cada situação (simulado, Microsoft desligada, ligada e ligada com cadastro incompleto); clique no botão com a Microsoft desligada; os testes de login existentes; tela em 7 tamanhos e 2 idiomas; suíte completa, gofmt, go vet e govulncheck.

## Risco
Pessoa clica no botão da Microsoft onde ele não funciona. Controle: o aviso explica e pede para usar usuário e senha.

Com a Microsoft ligada, pessoa comum tenta usuário e senha e recebe só "Usuário ou senha inválidos", sem saber que deve usar o botão da Microsoft. É consequência da retirada do aviso. A tentativa fica na trilha, mas não bloqueia a conta.
