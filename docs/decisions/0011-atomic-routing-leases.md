# ADR-0011 — Réservations atomiques de routage

- Statut : Accepté
- Date : 2026-07-22

## Contexte

Le scheduler pénalise `InflightRequests`, mais l'agent ne voit pas les requêtes
qui transitent par le gateway avant qu'elles atteignent Ollama. En outre, son
heartbeat arrive toutes les trois secondes : utiliser uniquement cette valeur
laisse une fenêtre où plusieurs requêtes concurrentes choisissent toutes le même
GPU alors que d'autres répliques sont libres.

Les métriques ajoutées au control plane ont rendu ce défaut observable : le score
était load-aware en théorie, mais la charge n'était pas réservée au moment du
choix.

## Décision

- `Server.Route` choisit et réserve un node dans une même section critique.
- Les réservations du control plane s'ajoutent à `InflightRequests` annoncé par
  l'agent avant le calcul du score.
- Chaque tentative est libérée par `ObserveRouteResult`, qu'elle réussisse ou
  échoue. Un retry réserve ensuite un autre node.
- `ReleaseRoute` permet une libération neutre quand aucun résultat backend ne
  doit être enregistré.
- L'endpoint `/internal/v1/nodes` expose la somme de la charge agent et des
  réservations du control plane.
- `/metrics` publie les requêtes, échecs et durées par node.

## Conséquences

- Deux requêtes simultanées voient immédiatement la charge qu'elles créent et
  se répartissent entre les répliques selon la pénalité du scheduler.
- La réservation est en mémoire et disparaît sans danger au redémarrage.
- Tout nouveau consommateur direct de `Server.Route` doit libérer sa réservation.
  Le gateway garantit ce cycle pour les réponses bufferisées, SSE et les retries.
- Cette primitive devient le socle des futures files interactives et batch : un
  job pourra être `pending`, `leased`, puis `acknowledged` avec la même logique.

## Déclencheur de réévaluation

- Plusieurs control planes actifs : les leases devront être partagés ou attribués
  par propriétaire avec expiration.
- Besoin de limites strictes par node/modèle plutôt qu'une pénalité de score.
- Backend exposant une file et un nombre de slots fiables en temps réel.
