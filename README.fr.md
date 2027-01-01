# BetaSeries pour Silo

**Français** · [English](README.md)

Une extension [Silo](https://github.com/Silo-Server/silo-server) qui marque comme vus sur [BetaSeries](https://www.betaseries.com) les films et épisodes que vous regardez. Elle utilise le webhook que BetaSeries propose pour Plex ; vous n'avez pas besoin d'un serveur Plex.

Elle envoie :

- les films et épisodes que vous terminez dans Silo
- les films et épisodes que vous marquez comme vus à la main

Seuls les visionnages postérieurs à la connexion sont envoyés. Rien n'est importé depuis BetaSeries, et marquer un élément comme non vu dans Silo ne change rien sur BetaSeries.

## Installer

Il faut un accès administrateur à Silo, sous Linux (x86-64 ou ARM64), avec ou sans Docker.

1. Allez dans **Admin → Integrations → Plugins**, ouvrez l'onglet **Catalog** et ajoutez sous **Repositories** :

   ```
   https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/releases/latest/download/catalog.json
   ```

2. Installez **BetaSeries** depuis le même onglet. Silo l'affiche comme non signée, ce qui est normal pour une extension tierce.

Répétez l'opération sur chaque serveur Silo. Les nouvelles versions arrivent par le même catalogue.

## Connecter un profil

1. Ouvrez [la page Plex de votre compte BetaSeries](https://www.betaseries.com/compte/plex). Elle affiche l'URL du webhook et le nom d'utilisateur Plex.
2. Dans Silo, ouvrez **Watch Providers** dans les réglages de votre profil et connectez **BetaSeries** :
   - **Nom d'utilisateur Plex** : exactement celui de la page BetaSeries. Laissez vide s'il est vide là-bas.
   - **API key** : collez l'URL complète du webhook (`https://www.betaseries.com/plex/webhook?token=…`). C'est Silo qui nomme ce champ, et une extension ne peut pas le renommer.
3. Terminez un épisode, puis vérifiez que BetaSeries le marque comme vu.

Ne sautez pas la dernière étape. BetaSeries répond la même chose qu'il accepte ou ignore un visionnage : Silo affiche donc « envoyé » même avec une mauvaise URL ou un mauvais nom.

L'URL du webhook donne accès à votre compte : traitez-la comme un mot de passe. Silo la chiffre, et l'extension ne l'écrit jamais dans les journaux.

## S'il manque un visionnage

- **Rien n'arrive :** comparez l'URL du webhook et le nom d'utilisateur Plex avec [la page BetaSeries](https://www.betaseries.com/compte/plex), puis déconnectez et reconnectez.
- **Il manque un épisode :** BetaSeries reconnaît les épisodes par leur identifiant TVDB. Vérifiez que l'épisode en a un dans Silo.
- **Il manque un film :** même chose avec son identifiant IMDb.
- **Il manque d'anciens visionnages :** ce que vous avez vu avant la connexion n'est pas envoyé.

Sous licence [MIT](LICENSE). Projet indépendant de BetaSeries, Plex et Silo.
