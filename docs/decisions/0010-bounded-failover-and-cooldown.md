# ADR-0010 — Failover borné et cooldown node/modèle

- Statut : Accepté
- Date : 2026-07-22

## Contexte

Un heartbeat récent prouve que l'agent vit, pas qu'Ollama réussira la prochaine
génération. Sans failover, une seule panne de backend produit un `502` alors que
d'autres répliques du modèle sont disponibles. Une rafale de requêtes peut aussi
retomber en boucle sur le même backend fautif.

Les proxys open source convergent sur ce pattern : KubeAI combine request retry
et éviction des mauvais backends ; LiteLLM combine retry, fallback et cooldown.
La revue complète est dans
[`OPEN-SOURCE-LANDSCAPE.md`](../OPEN-SOURCE-LANDSCAPE.md).

## Décision

- Le gateway tente au maximum **trois nodes distincts** pour une requête.
- Chaque node fautif est exclu des tentatives suivantes de cette requête.
- Une réponse non streamée peut être entièrement rejouée : ses fragments restent
  en mémoire et sont jetés si la tentative échoue.
- Une réponse SSE n'est rejouée que si **aucun token de contenu** n'a été envoyé.
  Après le premier token, l'erreur est signalée dans le flux sans retry, afin de
  ne jamais concaténer deux générations divergentes.
- Le control plane place le couple `(node, modèle)` fautif en cooldown pendant
  15 secondes. Les autres modèles du node restent éligibles.
- Une annulation ou deadline du client ne pénalise pas le node.

## Conséquences

- La panne d'une réplique devient transparente quand une autre est disponible.
- Le retry reste borné : pas de boucle infinie ni de tempête sur le parc.
- Le contrat `Router` accepte une liste d'exclusions ; le gateway publie les
  résultats via une interface optionnelle `RouteObserver`.
- Le cooldown est en mémoire. Un redémarrage du control plane le remet à zéro,
  ce qui est acceptable pour cette protection courte.
- Les erreurs après le premier token SSE restent visibles au client ; les masquer
  exigerait buffering, reprise déterministe ou protocole de checkpoint.

## Déclencheur de réévaluation

- Mesures montrant que 15 secondes est trop court/long selon le type d'erreur.
- Besoin d'un circuit breaker à états (`closed/open/half-open`) avec probe actif.
- Plusieurs control planes : l'état de cooldown devra être partagé ou dérivé de
  métriques externes.
- Backend capable de reprise déterministe à partir d'un checkpoint de génération.
