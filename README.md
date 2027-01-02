# BetaSeries pour Silo

Une extension [Silo](https://github.com/Silo-Server/silo-server) qui synchronise chaque profil avec son compte [BetaSeries](https://www.betaseries.com) et affiche la note moyenne que les membres du site donnent à vos films et séries.

> **Avant d'installer :** la connexion passe par un petit service qui, pour l'instant, n'accepte que les serveurs Silo de l'auteur. Sur un autre serveur, il faut [votre propre clé BetaSeries](#utiliser-votre-propre-clé).
>
> Vous utilisez déjà la 0.2.0 ? Chaque profil doit être [reconnecté](#venir-de-la-version-020) après la mise à jour.

## Ce qui est synchronisé

| | Silo → BetaSeries | BetaSeries → Silo |
|---|---|---|
| Films et épisodes vus, avec leur date | oui | oui |
| Revisionnages, avec leur date | oui, pour les membres du club BetaSeries | oui, le dernier de chaque titre |
| Liste à voir | oui | oui |
| Séries abandonnées (archives de BetaSeries) | oui, avec un réglage | oui, avec un réglage |
| Films et séries favoris | oui | oui |
| Vos notes de films et de séries | oui, arrondies | oui |

La synchronisation a lieu toutes les heures. Ce que vous terminez, ajoutez ou notez dans Silo est envoyé aussitôt, sauf l'ajout à la liste à voir d'un titre absent de la bibliothèque, qui attend la synchronisation.

À savoir :

- **Favoris ajoutés dans Silo :** une série absente de votre compte BetaSeries y est ajoutée, et rejoint donc aussi votre liste à voir. Un film doit déjà être dans votre compte : sinon, Silo affiche un avertissement et le favori est envoyé une fois le film vu ou ajouté à vos films « à voir ».
- **Favoris ajoutés sur BetaSeries :** un titre absent de la bibliothèque devient favori quand il y arrive.
- **Favoris retirés :** activez **Synchroniser les retraits des favoris** pour qu'un retrait passe de l'autre côté. Ce réglage est désactivé par défaut : sans lui, le favori revient à la synchronisation suivante.
- **Liste à voir :** elle correspond, sur BetaSeries, à vos films « à voir » et à toutes les séries de votre compte, sauf celles archivées. Ajouter un titre dans Silo ne change rien à ce que BetaSeries a déjà : un film vu reste vu, et une série archivée le reste, sauf si vous venez de l'ajouter vous-même dans Silo.
- **Titres retirés de la liste à voir :** activez **Synchroniser les retraits de la liste à voir** pour qu'un retrait passe de l'autre côté. Ce réglage est désactivé par défaut : sans lui, une série ou un film supprimé de BetaSeries y est remis par Silo à la synchronisation suivante, et un titre retiré dans Silo reste sur BetaSeries. L'activer plus tard envoie aussi les retraits déjà faits dans Silo. Avec lui, retirer un titre dans Silo ne fait rien perdre d'autre sur BetaSeries :
  - une série jamais commencée quitte votre compte ; une série commencée ou favorite est archivée, avec sa progression. Si vous reliez les séries abandonnées à vos archives, elle disparaît donc aussi de **Prochains épisodes** ;
  - un film à voir quitte votre compte, sauf s'il est favori ; un film vu reste vu.
- **Notes :** BetaSeries note sur 5, sans demi-point. Un 7/10 dans Silo devient 4/5 sur BetaSeries, puis 8/10 dans Silo à la synchronisation suivante. Avec l'option **Arrondir les notes à l'inférieur**, il devient 3/5, puis 6/10 ; un 1/10 reste 1/5. Changer cette option ne modifie pas les notes déjà envoyées. Si un titre a une note différente de chaque côté, à la première synchronisation par exemple, celle de Silo remplace celle de BetaSeries. BetaSeries n'accepte de note que pour les titres de votre compte : les autres attendent, avec un avertissement.
- **Notes retirées :** retirer la note d'une série passe dans les deux sens. Pour un film, BetaSeries garde la note malgré la demande : elle reste retirée dans Silo, avec un avertissement à chaque synchronisation. Une note impaire retirée moins d'une heure après avoir été donnée peut revenir, arrondie : retirez-la à nouveau.
- **Séries abandonnées :** retirer une série de **Reprendre la lecture** ou de **Prochains épisodes** l'abandonne dans Silo. Pour qu'elle soit aussi archivée sur BetaSeries, et inversement, activez **Relier les séries abandonnées à mes archives** dans les réglages BetaSeries du profil. Ce réglage est désactivé par défaut.
  - Dès la première synchronisation, toutes vos séries archivées disparaissent de ces deux rangées, sauf celles que vous avez regardées dans Silo depuis l'archivage : celles-là sortent des archives. BetaSeries ne donne pas toujours la date d'un archivage ancien : si une série que vous suivez disparaît, regardez-en un épisode.
  - Une série abandonnée quitte aussi votre liste à voir.
  - Regarder à nouveau un épisode annule l'abandon des deux côtés. La série revient alors dans votre liste à voir, et peut être demandée si elle manque à la bibliothèque.
  - Une série terminée que vous avez vue en entier ne compte pas comme abandonnée, même archivée : si une nouvelle saison sort, Silo vous la propose. Mais si vous activez ce réglage après la sortie de cette saison, la série disparaît : sortez-la des archives. Une série encore en cours compte comme abandonnée, même si vous êtes à jour.
  - Une série absente de votre compte BetaSeries y est ajoutée, puis archivée.
- **Séries terminées :** avec **Archiver les séries terminées**, aussi désactivé par défaut, une série est archivée quand vous en voyez le dernier épisode dans Silo, ou le marquez comme vu, si BetaSeries la dit terminée, ce qui comprend les séries annulées. Les épisodes spéciaux ne comptent pas, et la revoir ne change rien. Si elle se termine plus tard, ou si vous la finissez sur BetaSeries, archivez-la vous-même. Une série archivée dont vous regardez un nouvel épisode sort des archives.
- **Activité BetaSeries :** chaque archivage y apparaît.
- **Épisodes spéciaux :** ceux de la saison 0 sont synchronisés comme les autres. L'option **Ignorer les épisodes spéciaux** les laisse de côté dans les deux sens, sans toucher à ceux déjà synchronisés. Si vous la désactivez plus tard, ceux vus sur BetaSeries sont importés, mais ceux vus dans Silo entre-temps ne sont pas envoyés.
- **Revisionnages :** BetaSeries ne les enregistre que pour les membres de son club. Si vous l'êtes, activez **Envoyer les revisionnages (membres du club)** dans les réglages BetaSeries du profil : un film ou un épisode déjà vu que vous regardez à nouveau dans Silo est alors ajouté à vos revisionnages, avec sa date. Ce réglage est désactivé par défaut. Sans abonnement, il n'a aucun effet et Silo ne le signale pas.
  - Revoir un titre le même jour ne compte pas, pas plus qu'un visionnage antérieur au premier enregistré sur BetaSeries.
  - Ce que vous avez revu avant la connexion n'est jamais envoyé, même avec **Envoyer l'ancien historique**. Activer le réglage n'envoie pas non plus ce que Silo a déjà synchronisé.
  - Pour passer un épisode pendant un revisionnage, marquez-le comme non vu, puis comme vu : Silo ignore un épisode déjà vu que vous marquez à nouveau, sauf si vous aviez commencé à le revoir.
  - Attention aux titres vus sur BetaSeries mais pas dans Silo, comme ceux sans date : les marquer comme vus dans Silo compte aussi comme un revisionnage. Pour rattraper une série entière, désactivez d'abord le réglage.
  - Les visionnages que Silo importe d'un autre service, comme Trakt, comptent aussi.
- **Visionnages sans date :** Silo ne peut pas les importer.
- **Marquer comme non vu :** Silo ne le transmet pas, rien ne change donc sur BetaSeries.
- **Position de lecture :** BetaSeries ne l'enregistre pas. Le réglage **Importer la progression en pause** de Silo n'a donc aucun effet.

## Ce qui n'est pas possible

BetaSeries propose aussi des sous-titres et des collections, mais Silo ne permet pas encore à cette extension de les utiliser, ni d'afficher le logo du site :

- **Les sous-titres :** Silo les cherche uniquement sur OpenSubtitles, SubDL et SubSource, et une extension ne peut pas ajouter d'autre source. Une [proposition](https://github.com/Silo-Server/silo-plugin-sdk/issues/51) existe pour le permettre. BetaSeries n'a de toute façon des sous-titres que pour les épisodes, pas pour les films.
- **Les collections :** Silo peut remplir une collection à partir de listes de services qu'il connaît déjà, comme MDBList ou TMDB, mais pas à partir de celles d'une extension comme celle-ci.
- **Le logo à côté de la note des membres :** Silo affiche le nom des sources en texte. Seule TMDB a son logo.

Ces limites viennent de Silo, pas du service de connexion : utiliser votre propre clé n'y change rien.

## Installer l'extension

Il faut un accès administrateur à Silo, sous Linux (x86-64 ou ARM64), avec ou sans Docker.

1. Dans l'administration de Silo, allez dans **Intégrations → Extensions**, ouvrez l'onglet **Catalogue** et ajoutez ce dépôt sous **Dépôts** :

   ```
   https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/releases/latest/download/catalog.json
   ```

2. Installez **BetaSeries** depuis le même onglet. Silo l'affiche comme non signée, ce qui est normal pour une extension tierce.
3. Si votre serveur n'est pas l'un de ceux de l'auteur, saisissez [votre propre clé](#utiliser-votre-propre-clé) avant de connecter un profil.

Les nouvelles versions arrivent par le même catalogue.

### Essayer les versions de test

Les prochaines fonctions sont d'abord publiées dans une extension séparée, **BetaSeries (beta)**. Pour l'installer, ajoutez aussi ce dépôt :

```
https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries/releases/download/beta-channel/catalog.json
```

Elle s'installe à côté de la version normale et a ses propres réglages. Ne connectez pas un même profil aux deux : ses visionnages seraient envoyés deux fois. Pour passer de l'une à l'autre, déconnectez le profil de la première, puis connectez-le à la seconde.

## Utiliser votre propre clé

Par défaut, les profils se connectent grâce au [service de connexion](#le-service-de-connexion) de l'auteur, réservé pour l'instant à ses propres serveurs. Sur un autre serveur, utilisez votre propre clé BetaSeries :

1. Créez une clé sur [betaseries.com/compte/api](https://www.betaseries.com/compte/api), pour un projet personnel. Choisissez un nom sans « BetaSeries », que les conditions du site interdisent, et laissez l'adresse de retour (callback) vide. Vous obtenez une clé API et une clé secrète : il faut les deux.
2. Dans l'administration de Silo, ouvrez les paramètres de l'extension. Sous **Connexion à BetaSeries**, choisissez **Ma propre clé BetaSeries** et collez les deux clés.
3. Cliquez sur **Vérifier la connexion**, puis enregistrez. Le test contrôle la clé API. BetaSeries ne vérifie la clé secrète qu'à la connexion d'un profil : si elle est fausse, cette connexion échoue.

Silo chiffre la clé secrète et ne l'affiche plus. L'extension ne l'envoie qu'à BetaSeries.

Si vous hébergez [votre propre service](relay/README.md), gardez **Service de connexion** et indiquez son adresse. Elle doit commencer par `https://`, sauf si c'est une adresse IP locale (`http://192.168.1.20:8020`) ou un nom sans point (`http://relay:8020`).

Ces réglages servent quand un profil se connecte, et pour lire les [notes des membres](#afficher-la-note-des-membres). Un profil déjà connecté garde la clé avec laquelle il s'est connecté : ne la supprimez pas de BetaSeries tant qu'il s'en sert.

## Connecter un profil

1. Ouvrez **Fournisseurs de suivi** dans les paramètres de votre profil et connectez **BetaSeries**. Un code s'affiche.
2. Ouvrez [betaseries.com/device](https://www.betaseries.com/device), connectez-vous à votre compte et saisissez le code.
3. Revenez dans Silo et cliquez sur **Je l'ai saisi**.

L'historique déjà présent dans Silo n'est pas envoyé. Pour l'envoyer, activez **Envoyer l'ancien historique** juste après la connexion, avant la première synchronisation. Ensuite, il faut déconnecter le profil et le reconnecter.

Vous pouvez aussi désactiver **Importer l'historique de visionnage** ou **Importer les notes**. Pour ne plus envoyer ce que vous regardez, désactivez à la fois **Envoyer les changements de visionnage** et **Scrobbler la lecture**.

Toutes ces options se trouvent sous **Paramètres**, dans la carte BetaSeries.

Vos favoris, votre liste à voir et vos notes sont envoyés aussi. Les séries favorites ou à voir sont alors ajoutées à votre compte BetaSeries, et les films de la liste à voir y sont marqués « à voir ». Pour l'éviter, désactivez **Synchroniser les favoris**, **Synchroniser la liste à voir** ou **Envoyer les notes**.

Silo chiffre l'accès à votre compte, et l'extension ne l'écrit jamais dans les journaux.

## Afficher la note des membres

Silo peut afficher la note moyenne des membres de BetaSeries sur la page de chaque film et série, par exemple 4,5 sur 5, à côté de celles de TMDB et d'IMDb. Elle est la même pour tous les profils et n'a pas de rapport avec vos propres notes. Les épisodes n'en ont pas.

Elle est désactivée par défaut. Pour l'activer, un administrateur doit faire ces deux réglages :

1. **Ajouter BetaSeries aux métadonnées de la bibliothèque.** Dans l'administration de Silo, ouvrez **Bibliothèques**, puis les paramètres de la bibliothèque. Sous **Priorité des fournisseurs**, cochez **betaseries** au niveau des séries ou des films, laissez-le en dernier, puis enregistrez. Recommencez pour chaque bibliothèque voulue. S'il n'est pas dans la liste, voyez [plus bas](#en-cas-de-problème).
2. **Afficher la note.** Dans les paramètres **Bibliothèque et métadonnées**, activez **BetaSeries** sous **Notes**. Silo affiche au plus trois notes par titre, dont celles d'IMDb et de TMDB.

Pour voir la note d'un titre sans attendre, ouvrez sa page et choisissez **Actualiser les métadonnées** dans son menu.

Les titres déjà présents reçoivent leur note peu à peu, grâce à la tâche **Enrichissement groupé des métadonnées** : au plus 120 titres par minute, et moins pendant une analyse de la bibliothèque. Ensuite, une note change quand Silo actualise le titre.

Pour trouver ces notes, l'extension envoie les identifiants TMDB, IMDb ou TVDB de vos films et séries au [service de connexion](#le-service-de-connexion), ou directement à BetaSeries avec [votre propre clé](#utiliser-votre-propre-clé). Elle n'envoie ni titre, ni nom de fichier, ni nom de profil. Rien n'est envoyé tant que **betaseries** n'est pas coché sous **Priorité des fournisseurs**.

## Demander les titres qui manquent

Silo peut créer une demande pour chaque titre de votre liste à voir absent de la bibliothèque. Ajoutez un film « à voir » ou une série sur BetaSeries : la demande apparaît à la synchronisation suivante, avec la mention « via la liste à voir ».

- Les demandes doivent être activées, ainsi que **Demander les titres ajoutés à une liste à voir** dans leurs paramètres. Chaque profil peut refuser avec **Demander les titres ajoutés à ma liste à voir**.
- Dans les réglages BetaSeries du profil, trois options choisissent ce qui est demandé :
  - **Demander les films absents de la bibliothèque** et **Demander les séries absentes de la bibliothèque**, activées par défaut. Si vous en désactivez une, un titre absent de ce type n'est pas demandé, mais ne rejoint pas non plus la liste à voir, même s'il arrive plus tard dans la bibliothèque. Pour le garder dans la liste, utilisez plutôt le réglage de Silo ci-dessus. Attention : la réactiver demande aussi les titres ajoutés entre-temps, dans la limite fixée par Silo.
  - **Ne pas demander ce qui est sur mes plateformes**, désactivée par défaut. Elle utilise les plateformes cochées dans votre compte BetaSeries. Un titre absent de la bibliothèque mais disponible sur l'une d'elles, même en partie, n'est ni demandé ni ajouté à la liste à voir. Il l'est s'il quitte vos plateformes, ou si vous désactivez l'option.
- Ces options n'annulent aucune demande déjà faite. BetaSeries annonce parfois un film sur une plateforme avant qu'on puisse le regarder en France ; vous pouvez alors le demander vous-même dans Silo.
- Les titres déjà présents à la première synchronisation rejoignent la liste à voir sans être demandés.
- Les titres de votre liste à voir Silo absents de la bibliothèque et jamais demandés, par exemple ajoutés quand les demandes étaient désactivées, peuvent l'être après leur envoi sur BetaSeries, quelles que soient ces options.
- Un administrateur doit accepter les demandes, sauf si l'approbation automatique est activée.
- Silo limite le nombre de demandes de chaque compte, sauf pour les administrateurs. Au-delà, les titres sont demandés plus tard. Un administrateur peut changer cette **Limite de demandes**.

## Utiliser plusieurs serveurs Silo

Plusieurs serveurs peuvent partager le même compte BetaSeries : connectez le profil sur chacun. Un épisode vu sur le premier est marqué comme vu sur BetaSeries, puis sur le second à sa prochaine synchronisation, donc dans l'heure. Favoris, liste à voir et notes suivent le même chemin. Ce qu'un serveur reçoit de BetaSeries n'y est pas renvoyé : les serveurs ne se répondent pas en boucle.

- **Réglez les retraits de la même façon partout.** Activez **Synchroniser les retraits des favoris** et **Synchroniser les retraits de la liste à voir** sur tous les serveurs, ou sur aucun. Sinon, un titre retiré sur l'un peut être remis sur BetaSeries par l'autre.
- **Attention aux demandes si les bibliothèques sont différentes.** Une série commencée sur un serveur rejoint votre compte BetaSeries, et l'autre serveur la demande s'il ne l'a pas. Pour l'éviter, désactivez **Demander les titres ajoutés à ma liste à voir** dans le profil du serveur concerné. Pour ne bloquer que les films ou que les séries, utilisez plutôt les options BetaSeries décrites plus haut.
- Un revisionnage envoyé par un serveur apparaît en général sur l'autre à sa prochaine synchronisation, et au plus tard une semaine après. Si vous revoyez un titre plusieurs fois entre-temps, seul le dernier y est ajouté.
- Un titre absent d'un serveur n'est pas retiré de BetaSeries. Ce que vous en avez vu y apparaît s'il arrive plus tard dans la bibliothèque.
- Si vous notez un même titre différemment sur deux serveurs avant qu'ils se synchronisent, la dernière note envoyée l'emporte.
- Si vous retirez une série de la liste à voir sur un serveur et la remettez depuis l'autre dans la même heure, elle peut manquer sur le premier : ajoutez-la aussi sur celui-ci.
- **Séries abandonnées :** activez **Relier les séries abandonnées à mes archives** sur chaque serveur où vous voulez les masquer. Si vous reprenez une série sur un serveur et l'abandonnez depuis l'autre dans la même heure, l'abandon peut ne valoir que sur ce dernier : archivez-la alors sur BetaSeries. Un serveur connecté ou reconnecté après la sortie d'une nouvelle saison, ou sur lequel vous activez ce réglage après, peut masquer une série que vous aviez finie et archivée : sortez-la des archives.

## Venir de la version 0.2.0

La 0.2.0 envoyait seulement ce que vous regardiez, grâce au webhook Plex de BetaSeries. L'URL de ce webhook ne sert plus : après la mise à jour, plus rien n'est envoyé tant que le profil n'est pas reconnecté.

1. Si votre serveur n'est pas l'un de ceux de l'auteur, saisissez d'abord [votre propre clé](#utiliser-votre-propre-clé).
2. Déconnectez chaque profil de **BetaSeries**, puis [reconnectez-le](#connecter-un-profil) avec un code.
3. Pour envoyer aussi ce que vous avez vu avant cette connexion, activez aussitôt **Envoyer l'ancien historique**.

Un visionnage envoyé par la 0.2.0 peut apparaître deux fois dans l'historique de Silo après l'import, si BetaSeries l'a enregistré à quelques secondes d'écart.

## En cas de problème

- **Synchroniser sans attendre une heure :** un administrateur peut lancer **Synchroniser les fournisseurs de suivi** dans **Tâches planifiées**. Cela synchronise tous les profils.
- **Il manque un épisode :** BetaSeries le reconnaît à son identifiant TVDB, ou à celui de la série avec le numéro de l'épisode. Vérifiez qu'ils sont présents dans Silo.
- **Il manque un film :** même chose avec son identifiant IMDb ou TMDB.
- **Il manque une demande :** le titre doit avoir un identifiant TMDB sur BetaSeries, et la limite de demandes du compte ne doit pas être atteinte.
- **Un retrait de la liste à voir ne passe pas de l'autre côté :** Silo et BetaSeries doivent avoir le même identifiant IMDb pour ce titre. Sinon, retirez-le des deux côtés.
- **Une série abandonnée dans Silo n'est pas archivée :** elle l'a peut-être été avant l'activation de **Relier les séries abandonnées à mes archives**. Archivez-la sur BetaSeries, ou déconnectez le profil, reconnectez-le et activez ce réglage avant la première synchronisation. Vérifiez aussi que **Synchroniser les séries abandonnées** est activé, et que BetaSeries connaît la série.
- **« BetaSeries refuse cette connexion » :** déconnectez le profil, puis reconnectez-le. Pour ne pas perdre ce que vous avez vu entre-temps, activez aussitôt **Envoyer l'ancien historique** : ce qui est déjà vu sur BetaSeries n'est pas modifié. Les revisionnages faits entre-temps, eux, ne sont pas envoyés.
- **BetaSeries n'est pas sous « Priorité des fournisseurs » :** Silo n'ajoute pas une nouvelle source aux bibliothèques existantes quand il met l'extension à jour tout seul. Sur la page de l'extension, choisissez **Demander avant de mettre à jour** sous **Mises à jour**, puis installez la version suivante avec le bouton **Mettre à jour vers…**. Vous pouvez ensuite revenir à la mise à jour automatique. Ne désinstallez pas l'extension : il faudrait reconnecter chaque profil.
- **Il manque la note des membres :** vérifiez les deux réglages décrits [plus haut](#afficher-la-note-des-membres), puis actualisez les métadonnées du titre. Il lui faut un identifiant TMDB ou IMDb pour un film, TVDB ou IMDb pour une série, et au moins un vote sur BetaSeries. Si vous hébergez votre propre service, mettez-le à jour : les anciennes versions ne donnent pas les notes.
- **Silo refuse de réinitialiser les métadonnées d'un titre :** il refuse dès qu'une source cochée ne répond pas. Si c'est BetaSeries, réessayez quelques minutes plus tard, ou décochez-le le temps de la réinitialisation.
- **« Le service de connexion est privé » :** ce service n'accepte pas votre serveur. Utilisez [votre propre clé](#utiliser-votre-propre-clé).
- **Un profil n'arrive pas à se connecter :** un administrateur peut cliquer sur **Vérifier la connexion** dans les paramètres de l'extension pour en voir la raison. Avec votre propre clé, vérifiez aussi la clé secrète, que ce test ne contrôle pas.

## Le service de connexion

BetaSeries exige une clé secrète pour connecter un compte. Elle ne peut pas figurer dans une extension publique : un petit service, dans [relay/](relay/README.md), la garde et fait les connexions. Il lit aussi les [notes des membres](#afficher-la-note-des-membres), car l'extension ne reçoit la clé API qu'à la connexion d'un profil. Il ne conserve que ces notes, 24 heures en mémoire, sans retenir qui les a demandées. L'accès à votre compte passe par lui au moment de la connexion, mais il ne le garde pas. Son journal contient l'adresse IP des serveurs qu'il refuse. Pour tout le reste, l'extension parle directement à BetaSeries. Avec [votre propre clé](#utiliser-votre-propre-clé), ce service n'est jamais appelé.

Données fournies par [BetaSeries](https://www.betaseries.com). Sous licence [MIT](LICENSE). Projet indépendant de BetaSeries et de Silo.
