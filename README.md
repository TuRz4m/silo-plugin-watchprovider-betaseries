# BetaSeries pour Silo

Une extension [Silo](https://github.com/Silo-Server/silo-server) qui synchronise chaque profil avec son compte [BetaSeries](https://www.betaseries.com).

> **Version 0.3.0, en test.** La connexion passe par un petit service qui, pour l'instant, n'accepte que le serveur Silo de l'auteur. La version publique reste la [0.2.0](https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/tree/v0.2.0), qui utilise le webhook Plex de BetaSeries.

## Ce qui est synchronisé

| | Silo → BetaSeries | BetaSeries → Silo |
|---|---|---|
| Films et épisodes vus, avec leur date | oui | oui |
| Liste à voir | pas encore | oui |
| Films et séries favoris | oui | oui |
| Notes | pas encore | pas encore |

La synchronisation a lieu toutes les heures. Un film ou un épisode terminé dans Silo est envoyé aussitôt.

À savoir :

- **Favoris ajoutés dans Silo :** une série absente de votre compte BetaSeries y est ajoutée, et rejoint donc aussi votre liste à voir. Un film doit déjà être dans votre compte : sinon, Silo affiche un avertissement et le favori est envoyé une fois le film vu ou ajouté à vos films « à voir ».
- **Favoris ajoutés sur BetaSeries :** un titre absent de la bibliothèque devient favori quand il y arrive.
- **Favoris retirés :** activez **Synchroniser les retraits des favoris** pour qu'un retrait passe de l'autre côté. Ce réglage est désactivé par défaut : sans lui, le favori revient à la synchronisation suivante.
- **Liste à voir :** elle reçoit vos films « à voir » et toutes les séries de votre compte, sauf celles archivées. Retirer un titre sur BetaSeries ne le retire pas encore de Silo.
- **Visionnages sans date :** Silo ne peut pas les importer.
- **Marquer comme non vu :** Silo ne le transmet pas, rien ne change donc sur BetaSeries.
- **Position de lecture :** BetaSeries ne l'enregistre pas. Le réglage **Importer la progression en pause** de Silo n'a donc aucun effet.

## Installer

Il faut un accès administrateur à Silo, sous Linux (x86-64 ou ARM64), avec ou sans Docker.

1. Dans l'administration de Silo, allez dans **Intégrations → Extensions**, ouvrez l'onglet **Catalogue** et ajoutez ce dépôt sous **Dépôts** :

   ```
   https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/releases/download/beta-channel/catalog.json
   ```

2. Installez **BetaSeries (beta)** depuis le même onglet. Silo l'affiche comme non signée, ce qui est normal pour une extension tierce.

Les nouvelles versions de test arrivent par le même catalogue. La version de test s'installe à côté de la version publique : ne connectez pas un même profil aux deux, ses visionnages seraient envoyés deux fois.

## Connecter un profil

1. Ouvrez **Fournisseurs de suivi** dans les paramètres de votre profil et connectez **BetaSeries**. Un code s'affiche.
2. Ouvrez [betaseries.com/device](https://www.betaseries.com/device), connectez-vous à votre compte et saisissez le code.
3. Revenez dans Silo et confirmez.

L'historique déjà présent dans Silo n'est pas envoyé. Pour l'envoyer, activez **Envoyer l'ancien historique** juste après la connexion, avant la première synchronisation. Ensuite, il faut déconnecter le profil et le reconnecter.

Vous pouvez aussi désactiver **Importer l'historique de visionnage** ou **Synchroniser la liste à voir**.

Vos favoris sont envoyés aussi, et leurs séries ajoutées à votre compte BetaSeries. Pour l'éviter, désactivez **Synchroniser les favoris**.

Silo chiffre l'accès à votre compte, et l'extension ne l'écrit jamais dans les journaux.

## Demander les titres qui manquent

Silo peut créer une demande pour chaque titre de votre liste à voir absent de la bibliothèque. Ajoutez un film « à voir » ou une série sur BetaSeries : la demande apparaît à la synchronisation suivante, avec la mention « via la liste à voir ».

- Les demandes doivent être activées, ainsi que **Demander les titres ajoutés à une liste à voir** dans leurs paramètres. Chaque profil peut refuser avec **Demander les titres ajoutés à ma liste à voir**.
- Dans les réglages BetaSeries du profil, deux options choisissent ce qui est demandé :
  - **Demander les titres absents de la bibliothèque**, activée par défaut. Sans elle, un titre absent n'est pas demandé, mais ne rejoint pas non plus la liste à voir, même s'il arrive plus tard dans la bibliothèque. Pour le garder dans la liste, utilisez plutôt le réglage de Silo ci-dessus. Attention : le réactiver demande d'un coup les titres ajoutés entre-temps.
  - **Ne pas demander ce qui est sur mes plateformes**, désactivée par défaut. Elle utilise les plateformes cochées dans votre compte BetaSeries. Un titre absent de la bibliothèque mais disponible sur l'une d'elles, même en partie, n'est ni demandé ni ajouté à la liste à voir. Il l'est s'il quitte vos plateformes, ou si vous désactivez l'option.
- Ces options n'annulent aucune demande déjà faite. BetaSeries annonce parfois un film sur une plateforme avant qu'on puisse le regarder en France ; vous pouvez alors le demander vous-même dans Silo.
- Les titres déjà présents à la première synchronisation rejoignent la liste à voir sans être demandés.
- Les demandes attendent votre accord, sauf si l'approbation automatique est activée.

## Venir de la version 0.2.0

Connectez à nouveau chaque profil avec un code : l'URL du webhook ne sert plus. Pour envoyer aussi les visionnages que la 0.2.0 avait refusés parce qu'ils dataient d'avant la connexion, déconnectez d'abord le profil, puis activez **Envoyer l'ancien historique** dès qu'il est reconnecté.

Un visionnage envoyé par la 0.2.0 peut apparaître deux fois dans l'historique de Silo après l'import, si BetaSeries l'a enregistré à quelques secondes d'écart.

## En cas de problème

- **Synchroniser sans attendre une heure :** un administrateur peut lancer **Synchroniser les fournisseurs de suivi** dans **Tâches planifiées**. Cela synchronise tous les profils.
- **Il manque un épisode :** BetaSeries le reconnaît à son identifiant TVDB, ou à celui de la série avec le numéro de l'épisode. Vérifiez qu'ils sont présents dans Silo.
- **Il manque un film :** même chose avec son identifiant IMDb ou TMDB.
- **Il manque une demande :** le titre doit avoir un identifiant TMDB sur BetaSeries.
- **« BetaSeries refuse cette connexion » :** déconnectez le profil, puis reconnectez-le. Pour ne pas perdre ce que vous avez vu entre-temps, activez aussitôt **Envoyer l'ancien historique** : ce qui est déjà vu sur BetaSeries n'est pas modifié.
- **« Le service de connexion est privé » :** voir l'avertissement en haut de cette page.

## Le service de connexion

BetaSeries exige une clé secrète pour connecter un compte. Elle ne peut pas figurer dans une extension publique : un petit service, dans [relay/](relay/README.md), la garde et ne sert qu'à la connexion. Il n'enregistre rien. Ensuite, l'extension parle directement à BetaSeries.

Données fournies par [BetaSeries](https://www.betaseries.com). Sous licence [MIT](LICENSE). Projet indépendant de BetaSeries et de Silo.
