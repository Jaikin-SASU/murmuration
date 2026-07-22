# Changelog

Toutes les versions notables de Murmuration. Format inspiré de
[Keep a Changelog](https://keepachangelog.com/fr/), versionnage [SemVer](https://semver.org/lang/fr/).

## [Unreleased]

### Ajouté
- ADR-0009 : piste backend CPU-native `bitnet-cpp` pour modèles BitNet/1.58-bit.
- CLI exécutable `murmur server|agent|version`, avec arrêt propre et validation
  stricte de la configuration.
- Proxy d'inférence agent→Ollama : annonce automatique de l'adresse LAN sans
  exposer directement l'instance Ollama locale.
- Failover sur trois nodes distincts maximum, avec retry SSE uniquement avant le
  premier token et cooldown de 15 s par couple node/modèle.
- Revue des projets voisins (exo, LocalAI, KubeAI, LiteLLM, llm-d, Petals,
  llama.cpp) et backlog de concepts transposables.
- Télémétrie Prometheus native sur `/metrics` : requêtes, succès/échecs, retries,
  tokens, in-flight et durée cumulée par modèle.
- Réservations atomiques au routage : la charge créée par le gateway alimente
  immédiatement le score du scheduler et les métriques par node.

### Sécurité
- Le Bearer token protège aussi le plan de contrôle (heartbeats et inventaire)
  et le proxy d'inférence entre le serveur et chaque agent.

### Modifié
- Le routage serveur peut essayer plusieurs backends annoncés par les nodes via
  une factory injectée ; la factory par défaut reste limitée à Ollama.
- Un échec temporaire du probe Ollama ne vide plus la liste des modèles connus.

## [v0.2.0] — 2026-06-25

### Ajouté
- **Détection GPU automatique** sur l'agent : NVIDIA via `nvidia-smi`, Apple
  Silicon via `system_profiler` + mémoire unifiée. La VRAM libre est rafraîchie à
  chaque heartbeat, ce qui affine le score du scheduler en temps réel.
  Les flags `--gpu-vendor`/`--gpu-vram-mb` deviennent un override manuel.

### Feuille de route (prochaines versions)
- v0.3 — Connecteur Active Directory (inventaire + présence + auth).
- v0.3 — Mode nuit : pipeline llama.cpp RPC sur 2-4 nœuds.
- Détection de présence native Windows/macOS, file batch durable, packaging GPO/MSI.
- Recherche : sharding optimisé par IA (Fable/Mythos).

Voir les [issues](https://github.com/Jaikin-SASU/murmuration/issues) et
[milestones](https://github.com/Jaikin-SASU/murmuration/milestones).

## [v0.1.0] — 2026-06-25

### Ajouté
- Control plane (`murmur server`) : gateway OpenAI-compatible (chat + models,
  streaming SSE), scheduler présence-aware « gros GPU d'abord », registry à
  expiration par heartbeat, auth par token.
- Agent (`murmur agent`) : superviseur local cross-plateforme, garde-fou de
  présence, heartbeat + télémétrie, backend Ollama.
- Interface `backend.Backend` pluggable (Ollama + Fake).
- CI (vet + tests race + cross-build), Makefile, documentation (8 ADR).
