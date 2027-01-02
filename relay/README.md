# Service de connexion

Pour connecter un compte, BetaSeries exige la clé secrète de l'application, qui ne peut pas figurer dans une extension publique. Ce petit service garde la clé sur un seul serveur et fait les deux appels qui en ont besoin. Il donne aussi la note moyenne d'un film ou d'une série, sans dévoiler la clé API. Pour le reste, l'extension parle directement à BetaSeries.

Le service n'écrit rien sur le disque. Il garde les notes 24 heures en mémoire, pour 10 000 titres au plus, sans retenir qui les a demandées. Il n'écrit jamais dans ses journaux la clé secrète, un code de connexion, un jeton ou les titres demandés.

| Route | Rôle |
|---|---|
| `POST /v1/device` | Commence une connexion et renvoie le code à afficher |
| `POST /v1/token` | Reçoit `{"device_code": "…"}` et renvoie `pending`, `expired`, `denied`, ou `authorized` avec le jeton et la clé publique de l'application |
| `POST /v1/rating` | Reçoit `{"type": "movie", "tmdb": "603"}` et renvoie `{"found": true, "mean": 4.34, "votes": 5990}`, ou `{"found": false}`. Un film (`movie`) se cherche par `tmdb` ou `imdb`, une série (`show`) par `tvdb` ou `imdb` |
| `GET /healthz` | Indique si le service fonctionne |

## Le lancer

Il faut Docker et un proxy HTTPS, comme nginx, Caddy ou Traefik.

Récupérez d'abord le code :

```sh
git clone https://github.com/TuRz4m/silo-plugin-watchprovider-betaseries.git
cd silo-plugin-watchprovider-betaseries/relay
```

1. Dans ce dossier, copiez `.env.example` vers `.env` et remplissez-le :

   ```sh
   cp .env.example .env
   chmod 600 .env
   ```

   Le service ne démarre pas si `RELAY_ALLOWED_IPS` est vide. Si vous ne connaissez pas encore l'adresse de votre serveur Silo, mettez `192.0.2.1`, une adresse qui n'existe pas, puis [trouvez la bonne](#choisir-qui-peut-lutiliser) une fois le service lancé.

2. Lancez le service :

   ```sh
   docker compose up -d --build
   docker compose ps        # doit afficher « healthy »
   ```

   Pour mettre à jour le service plus tard, lancez `git pull`, puis la même commande `docker compose up -d --build`.

3. Dirigez votre adresse HTTPS vers `127.0.0.1:8020`, comme expliqué ci-dessous.
4. Dans l'administration de Silo, indiquez cette adresse dans les paramètres de l'extension, sous **Adresse du service**, cliquez sur **Vérifier la connexion**, puis enregistrez. Ce test ne contrôle pas la clé secrète : si elle est fausse, un profil ne peut pas se connecter et le journal du service indique `BetaSeries refused a login`.

Pour un seul serveur Silo, ce service n'est pas nécessaire : saisissez plutôt [votre propre clé](../README.md#utiliser-votre-propre-clé) dans l'extension.

## Derrière votre proxy HTTPS

Le proxy doit indiquer au service qui est le visiteur, dans l'en-tête `X-Forwarded-For`.

- **nginx :** `proxy_pass http://127.0.0.1:8020;` et `proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;`
- **Caddy :** `reverse_proxy 127.0.0.1:8020` suffit.
- **Nginx Proxy Manager :** voir [plus bas](#nginx-proxy-manager).
- **Un autre proxy dans Docker, ou sur une autre machine :** suivez les étapes 1 et 2 [plus bas](#nginx-proxy-manager).
- **Cloudflare devant votre proxy :** ne mettez jamais les réseaux de Cloudflare dans `RELAY_TRUSTED_PROXIES`. Ses clients peuvent envoyer des requêtes depuis ces réseaux, avec l'adresse de leur choix. Laissez plutôt votre proxy trouver le visiteur, et n'acceptez que les connexions venant de Cloudflare. Avec nginx :

  ```nginx
  # Une ligne pour chaque réseau de https://www.cloudflare.com/ips
  set_real_ip_from 173.245.48.0/20;
  real_ip_header CF-Connecting-IP;
  proxy_set_header X-Forwarded-For $remote_addr;
  ```

Le service ne croit cet en-tête que s'il vient d'une adresse de `RELAY_TRUSTED_PROXIES`. Si le proxy est sur la même machine, tout ce qui tourne sur cette machine peut donc utiliser le service : n'y laissez que des programmes de confiance. Les visiteurs doivent passer par le proxy : le port 8020 ne doit pas être accessible depuis internet. Depuis un autre réseau, `curl http://votre-service.example:8020/healthz` doit échouer.

### Nginx Proxy Manager

Le proxy n'a besoin que de l'adresse de votre serveur et du port 8020. Il n'a pas à rejoindre le réseau Docker du service.

1. Dans le `.env` du service, renseignez `RELAY_HOST_IP` :
   - Proxy dans Docker sur la même machine : `172.17.0.1`. C'est l'adresse de la machine pour Docker, inaccessible de l'extérieur.
   - Proxy sur une autre machine : l'adresse locale de la machine du service, par exemple `192.168.1.20`.

   N'utilisez jamais `0.0.0.0` ni une adresse publique : le port 8020 serait ouvert à internet. Un pare-feu comme `ufw` n'y change rien, car Docker le contourne.

2. Renseignez `RELAY_TRUSTED_PROXIES`, puis lancez `docker compose up -d` :
   - Proxy sur la même machine : `172.30.77.1`. C'est l'adresse que Docker montre au service pour tout ce qui vient de sa propre machine.
   - Proxy sur une autre machine : l'adresse de cette machine.

3. Ajoutez un hôte avec votre domaine, le schéma `http`, l'adresse de l'étape 1 et le port `8020`. Dans l'onglet **SSL**, demandez un certificat et activez **Force SSL**.

4. Dans son onglet **Advanced** (l'icône d'engrenage dans les versions récentes), collez :

   ```nginx
   set_real_ip_from 127.0.0.1;
   ```

   Ne sautez pas cette étape. Par défaut, Nginx Proxy Manager laisse les visiteurs qui passent par Cloudflare ou Amazon CloudFront donner l'adresse de leur choix : ils pourraient se faire passer pour votre serveur Silo. Si vous utilisez le proxy de Cloudflare pour ce domaine, collez plutôt les lignes Cloudflare ci-dessus, sans la ligne `proxy_set_header`.

## Choisir qui peut l'utiliser

`RELAY_ALLOWED_IPS` contient les adresses autorisées à se connecter, telles que le service les voit. Pour trouver celle de votre serveur Silo, lancez ceci sur ce serveur, puis regardez le journal du service :

```sh
curl -X POST https://votre-service.example/v1/device
docker compose logs relay    # sur le serveur du service
```

- `client=203.0.113.7` : c'est l'adresse à ajouter, **si c'est bien celle de votre serveur Silo**. Pour en être sûr, envoyez la même requête depuis un autre réseau, comme un téléphone sans Wi-Fi : le journal doit montrer une autre adresse. Sinon, le proxy cache ses visiteurs, et ajouter l'adresse laisserait entrer tout le monde.
- `connection=…` avec un message sur `RELAY_TRUSTED_PROXIES` : l'adresse du proxy manque dans ce réglage. **Ne mettez pas** cette adresse dans `RELAY_ALLOWED_IPS`.

Après avoir modifié `.env`, relancez `docker compose up -d`. Pour ouvrir le service à tous, mettez `RELAY_ALLOWED_IPS=*`.

Chaque adresse peut commencer 5 connexions et demander 250 notes par minute, et toutes les adresses réunies 60 connexions et 1 200 notes.

Les notes et les connexions utilisent la même clé BetaSeries. Pour que les notes ne gênent pas les connexions :

- elles ont leurs propres limites ;
- au plus 400 par minute sont demandées à BetaSeries, les autres doivent déjà être en mémoire ;
- si BetaSeries demande de ralentir, le service ne lui demande plus de notes pendant le temps indiqué, une heure au plus.

BetaSeries ne publie pas ses propres limites. Avant d'ouvrir le service à tous, parlez-lui de cet usage.

## Réglages

| Réglage | Obligatoire | Rôle |
|---|---|---|
| `BETASERIES_CLIENT_ID` | oui | La clé de l'application |
| `BETASERIES_CLIENT_SECRET` | oui, ou le suivant | La clé secrète de l'application |
| `BETASERIES_CLIENT_SECRET_FILE` | | Un fichier qui contient la clé secrète, comme un secret Docker. Gardez-le hors de ce dépôt |
| `RELAY_ALLOWED_IPS` | oui | Qui peut utiliser le service, ou `*` |
| `RELAY_TRUSTED_PROXIES` | derrière un proxy | Les adresses de vos proxys HTTPS |
| `RELAY_HOST_IP` | | L'adresse de cette machine où Docker ouvre le port 8020, `127.0.0.1` par défaut |
| `RELAY_ADDR` | | Où le service écoute dans son conteneur, `:8020` par défaut |
