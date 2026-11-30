# Despliegue con docker compose

Este directorio levanta un servidor lipstick con su base de datos PostgreSQL. Es una sola instancia: NATS no hace falta. Para un cluster, ver README.md.
Es el despliegue oficial de una sola máquina; la imagen se construye desde el `Dockerfile` de la raíz.

## Primera vez

```bash
cd deploy
mkdir -p secrets
printf '%s' "$(openssl rand -hex 24)" > secrets/db_password.txt   # la contraseña de PostgreSQL
```

Pon **la misma contraseña** en `lipstick/config.yml`, en `database.password` (el servidor no sabe leerla de un archivo).
Revisa también `database.database` y, si quieres, los puertos.

```bash
docker compose up -d --build
docker compose ps            # lipstick y postgres deben estar Up; postgres, healthy
docker compose logs -f lipstick
```

Después crea la cuenta de administración (pedirá la contraseña y la configuración de 2FA en la terminal):

```bash
docker compose run --rm lipstick -c /etc/lipstick/config.yml admin create -username NOMBRE
```

La admin API escucha en `127.0.0.1` dentro del contenedor, así que el panel no es accesible desde fuera del contenedor. Para administrar, usa `docker compose run` como arriba, o cambia `admin.address` bajo tu propio control de acceso.

## Puertos

| Puerto del host | Qué es |
|---|---|
| 5050 | Público: visitantes y clientes del túnel (HTTPS). Los clientes se conectan al subdominio `proxy.tunnel_host` de `lipstick/config.yml`. Es lo único que se publica. |

Pon en `lipstick/config.yml` tu subdominio de túnel (`proxy.tunnel_host`) y asegúrate de que su certificado lo cubra. Los clientes usan `https://<tunnel_host>:5050`.

PostgreSQL no publica puertos: solo es accesible desde la red de compose.

## Datos y copias

- `postgres-data`: la base de datos.
- `lipstick-state`: en `/var/lib/lipstick`, la clave de cifrado `secret.key`, los certificados y las copias `backups/` que el servidor escribe antes de cada migración que cambia datos.

**Respalda `secret.key` junto con la base.** Sin ella no se pueden leer las claves de dominio ni los secretos de visitantes guardados.

Copia de la base a mano (en formato que `pg_restore` lee):

```bash
docker compose exec -T postgres pg_dump -Fc -U postgres lipstick > lipstick-$(date +%F).dump
docker run --rm -v lipstick_lipstick-state:/s alpine tar -C /s -cf - secret.key > secret-$(date +%F).tar
```

El nombre del volumen lleva el prefijo del proyecto (`lipstick_`). Comprueba con `docker volume ls`.

## Actualizar

```bash
git pull
docker compose up -d --build
```

Antes de actualizar, haz la copia de la base de arriba. Si una versión nueva trae migraciones que cambian datos, el servidor hace una copia propia en `lipstick-state/backups/` antes de aplicarlas; si esa copia falla, no cambia nada y no arranca. Revisa los registros tras cada actualización: `docker compose logs lipstick`.

## Certificados

Si `certs/server.crt` y `certs/server.key` no existen en `lipstick-state`, el servidor crea un certificado autofirmado al arrancar. Para usar tu certificado, cópialo en el volumen con los nombres de arriba y reinicia (`docker compose restart lipstick`). El servidor no recarga certificados en caliente.

## Parar y borrar

```bash
docker compose down          # para los contenedores y conserva los datos
docker compose down -v       # además borra los volúmenes: la base y secret.key. Irreversible.
```
