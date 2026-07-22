# Paysage open source et concepts à reprendre

> Revue ciblée au 2026-07-22. L'objectif n'est pas de réécrire ces projets,
> mais d'importer les primitives qui servent un parc de bureau Windows/macOS
> sur LAN ordinaire. Aucun code tiers n'est copié dans Murmuration à ce stade.

## Comparatif

| Projet | Licence | Concept fort | Décision Murmuration |
|---|---|---|---|
| [exo](https://github.com/exo-explore/exo) | Apache-2.0 | découverte automatique, vue temps réel de la topologie, partitionnement pondéré par mémoire, nœud coordinateur sans worker | Reprendre la mesure de topologie et le rôle control-only ; différer le mesh et le sharding interactif |
| [LocalAI](https://github.com/mudler/LocalAI) | MIT | séparation nette entre fédération (une requête sur un node) et worker/sharding (tous les nodes), token partagé, auto-enrôlement | Même séparation dans le vocabulaire et l'architecture ; garder le control plane central adapté à l'AD |
| [KubeAI](https://github.com/kubeai-project/kubeai) | Apache-2.0 | proxy model-aware, file pendant scale-from-zero, retry des mauvais backends, routage prefix-cache-aware | Retry/failover repris maintenant ; file durable ensuite ; affinité de préfixe seulement quand le backend expose un cache exploitable |
| [LiteLLM](https://github.com/BerriAI/litellm) | MIT hors répertoire enterprise | retry, fallback, cooldown, clés virtuelles, quotas et observabilité | Cooldown node/modèle repris maintenant ; quotas/usage après l'identité AD |
| [llm-d](https://github.com/llm-d/llm-d) | Apache-2.0 | endpoint picker pluggable, routage load/KV-cache-aware, latence prédite | Garder le scheduler à politiques injectables ; ajouter TTFT/tok/s avant tout prédicteur |
| [Petals](https://github.com/bigscience-workshop/petals) | MIT | pipeline tolérant un réseau dynamique, monitoring de swarm, groupes privés | Source de recherche pour le mode nuit ; ne pas viser le swarm public ni la latence interactive |
| [llama.cpp](https://github.com/ggml-org/llama.cpp) | MIT | backend matériel très large, RPC, serveur OpenAI, speculative decoding | Backend nuit utile, mais jamais exposé directement : plusieurs avis de sécurité concernent RPC/server |

## Concepts intégrés immédiatement

1. **Proxy agent minimal** : Ollama reste sur localhost ; seul `/api/chat` est
   relayé sur le LAN, sous Bearer token.
2. **Retry borné et sûr** : trois nodes maximum. Une réponse bufferisée peut
   repartir ailleurs ; un stream ne repart que tant qu'aucun token n'a été émis.
3. **Cooldown par node et modèle** : un échec retire le couple du routage pendant
   15 secondes, sans condamner les autres modèles de la machine.
4. **Last-known-good telemetry** : un probe Ollama/GPU manqué ne détruit pas la
   dernière capacité valide.
5. **Observabilité native** : `/metrics` mesure le succès, les erreurs, les
   retries, les tokens, l'in-flight et la durée par modèle sans imposer Prometheus
   ou une autre dépendance au binaire.
6. **Leases de routage** : le choix d'un node réserve immédiatement un slot
   logique ; les requêtes concurrentes sont distribuées avant le heartbeat suivant.

Voir [ADR-0010](decisions/0010-bounded-failover-and-cooldown.md).

## Backlog inspiré, par rendement

### P0 — rendre le pool mesurable *(socle livré)*

- métriques Prometheus sans dépendance : requêtes, erreurs, retries, tokens,
  durée et in-flight ; TTFT/tok/s/node choisi restent la prochaine extension ;
- endpoint d'état distinguant `alive`, `ready`, `cooldown` et `active-user` ;
- tests chaos : backend lent, coupure après le premier token, heartbeat perdu,
  retour utilisateur pendant une génération.

### P1 — exploiter réellement 30 postes

- file durable model-aware pendant chargement/scale-from-zero, comme KubeAI ;
- catalogue de modèles avec taille, backend, RAM/VRAM requise et politique de
  placement, inspiré des model cards exo/KubeAI ;
- commandes serveur→agent au heartbeat : charger, décharger, drainer ;
- endpoints OpenAI `/v1/embeddings` et `/v1/responses`, très rentables pour les
  postes CPU/Apple et la compatibilité client ;
- quotas par identité lorsque l'auth AD existe.

### P2 — accélération guidée par les mesures

- mesure périodique latence/bande passante entre nodes et constitution de groupes
  nuit de 2 à 4 machines, inspirée de la vue topologique exo ;
- affinité de conversation/préfixe si un backend expose explicitement son cache ;
- speculative decoding local sur les gros nodes avant tout sharding réseau ;
- adaptateur llama.cpp/MLX nuit derrière un tunnel authentifié et isolé.

## Concepts volontairement non repris maintenant

- **Kubernetes, PostgreSQL, NATS** : excellents à grande échelle, disproportionnés
  pour ~30 postes et contraires au binaire stdlib-only actuel.
- **DHT/libp2p public** : l'AD fournit déjà inventaire et frontière de confiance ;
  mDNS pourra être une option de bootstrap LAN, pas la source de vérité.
- **Prefix-aware routing immédiat** : Ollama ne publie pas encore au scheduler un
  état de KV cache fiable ; simuler cette donnée ferait complexité sans gain.
- **llama.cpp RPC exposé au LAN** : le projet amont déconseille RPC en réseau non
  fiable et a publié plusieurs avis critiques. Le mode nuit devra être isolé.
