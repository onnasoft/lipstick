# Guía del operador

Para quien instala, mantiene y recupera un servidor Lipstick. La referencia de cada clave de
configuración está en el [README](../README.md#referencia-del-servidor). Aquí están los
procedimientos. Cuando algo no existe todavía, lo digo.

## Qué hay que respaldar

| Qué | Dónde (por defecto) | Sin esto |
|---|---|---|
| Base de datos | PostgreSQL, `database` en la configuración | Se pierden dominios, usuarios visitantes, historial y auditoría |
| Clave de cifrado | `secrets.key_file`, por defecto `secret.key` en el directorio de trabajo | Las claves de dominio y los secretos de visitantes guardados son ilegibles |
| Configuración | `server/config.yml` | Hay que volver a escribirla |
| Certificado y clave TLS | `tls.certificate_path` y `tls.key_path` | Hay que emitir uno nuevo |

**La clave de cifrado va aparte de la base de datos.** Una copia de la base no sirve sin
`secret.key`, y guardarlos juntos en el mismo disco anula la protección que da el cifrado. Guárdela
en otro lugar, con permisos 0600.

## TLS con certificado real

Lipstick necesita un certificado y una clave en los rutas de `tls`. El servidor los lee al
arrancar y **no los recarga**: para usar un certificado nuevo hay que reiniciar.

1. Emita el certificado para los nombres que usarán sus dominios (con la herramienta de su
   autoridad, por ejemplo `certbot`).
2. Coloque los dos archivos y dele permisos al usuario del servicio:
   ```bash
   chown lipstick:lipstick /etc/lipstick/certs/server.crt /etc/lipstick/certs/server.key
   chmod 0600 /etc/lipstick/certs/server.key
   ```
3. En `config.yml`:
   ```yaml
   tls:
     certificate_path: "/etc/lipstick/certs/server.crt"
     key_path: "/etc/lipstick/certs/server.key"
   ```
4. Reinicie el servicio y compruebe la respuesta del túnel:
   ```bash
   openssl s_client -connect su-servidor:5051 -servername su-servidor </dev/null | openssl x509 -noout -dates
   ```

**Renovación.** Cada renovación exige un reinicio del servidor. Programe la renovación y el reinicio
juntos, y compruebe la fecha con el comando anterior después.

**Caducidad.** El servidor exporta la fecha de caducidad en la métrica
`lipstick_tls_certificate_expiry_timestamp_seconds` (segundos Unix). Avisa en el log durante los 30
días anteriores a la caducidad, y registra un error cuando ya ha caducado. Vigile esa métrica: el
aviso del log llega tarde si nadie lo lee.

**Certificado generado.** Si faltan los dos archivos, un servidor único crea un certificado
autofirmado al arrancar. Sirve para pruebas. Con un certificado autofirmado los clientes necesitan
desactivar la verificación o confiar en el certificado a mano; no lo use en producción.

**Clúster.** Todos los servidores usan el mismo certificado, copiado a mano. Un servidor del clúster
no genera certificados: si faltan, se niega a arrancar y lo informa. Los demás servidores confían en
el certificado propio o en la autoridad que indique `cluster.ca_file`.

## Respaldos

El servidor hace una copia de la base **solo antes de aplicar migraciones** de esquema, en
`database.backup_dir`. No hace copias periódicas: eso es responsabilidad del operador.

Copia periódica con `pg_dump` (formato personalizado, comprimido):

```bash
PGPASSWORD="$DB_PASSWORD" pg_dump -Fc -h localhost -U lipstick -f \
  /srv/respaldos/lipstick-$(date +%Y%m%d-%H%M).dump lipstick
chmod 0600 /srv/respaldos/lipstick-*.dump
```

Programe el comando con `cron` o un temporizador de systemd, con la frecuencia que acepte perder.
Copie `secret.key` aparte, una sola vez y cada vez que cambie.

Las copias que hace el servidor y las que hace usted tienen permisos 0600 y son legibles solo por el
propietario. Aun así, contienen nombres de dominio, usuarios visitantes, historial y auditoría.

## Restaurar

Pruebe la restauración en otra base antes de necesitarla, al menos una vez al trimestre.

1. Pare el servicio: `systemctl stop lipstick`.
2. Restaure la copia. `--clean --if-exists` borra los objetos antes de recrearlos:
   ```bash
   PGPASSWORD="$DB_PASSWORD" pg_restore -h localhost -U lipstick -d lipstick \
     --clean --if-exists /srv/respaldos/lipstick-20261120-0300.dump
   ```
3. Ponga la `secret.key` que corresponde a esa copia. Si no coincide, los dominios y secretos
   cifrados no se pueden leer: el error dice `cannot be decrypted with this key`.
4. Arranque: `systemctl start lipstick`. Si la copia es anterior a una migración, el servidor aplica
   de nuevo las que faltan, con su propia copia previa.
5. Compruebe `curl -s https://su-servidor:5052/ready` (desde el propio servidor) y que sus clientes se
   conectan.

## Si falla la base de datos

Síntomas y qué hacer:

- **`/ready` responde 503 con la razón `database`.** Es la señal principal. Restaure la conexión a
  PostgreSQL (red, contraseña, servicio parado). El servidor se recupera sin reiniciarse: lo
  comprobamos con un PostgreSQL parado y vuelto a arrancar.
- **El alta de un cliente de túnel responde 401 "Unauthorized" cuando la base no responde.** Es la
  misma respuesta que a un cliente con clave incorrecta: a propósito, para que el puerto público no
  revele qué dominios existen. En el log queda `Unable to get domain` con el error completo. Ese
  mensaje también aparece para un dominio que no existe, así que mire el texto del error: una
  caída de la base muestra un error de conexión, no "record not found".
- **El historial de peticiones da error y las peticiones nuevas no se guardan en la base.** Se
  registra el error. Las demás funciones siguen, pero sin persistencia.

No hemos probado todavía qué pasa con las conexiones de túnel que ya estaban abiertas durante una
caída de la base. Compruébelo en su entorno antes de depender de ello.

## Si falla NATS

NATS solo lo usa el clúster. Un servidor único no abre la conexión en tiempo de ejecución, aunque
la configuración exige `nats.url` (la validación lo pide siempre; es una incoherencia que
anotamos).

- **`/ready` responde 503 con la razón `nats`** (solo en clúster). Restaure NATS. El servidor vuelve
  a conectarse solo: lo probamos con NATS parado y vuelto a arrancar.
- **Mientras NATS está caído**, cada servidor sigue con sus propios clientes. Un servidor del clúster
  que cae en ese tiempo deja de ser visible para los demás, que lo dejan de enrutar tras 15 s. Los
  cambios de dominio hechos en ese tiempo **no llegan a los demás servidores**: NATS no los guarda.
- **Después de una caída larga de NATS**, desconecte los clientes afectados desde el panel (botón
  de desconexión en la lista de clientes del dominio). Al reconectar, validan su configuración con la
  base actual.

## Rotación de claves

**Clave de un dominio (la que usa el cliente).** Hay dos formas:

- Cambiar la clave: `PATCH` del dominio con un `apiKey` nuevo de al menos 32 caracteres. El cliente
  antiguo queda fuera. Cambie la clave en la configuración del cliente y reinícielo. En clúster, el
  cambio se propaga y los clientes se desconectan en todos los servidores.
- Revocar primero: `POST /domains/{nombre}/key/revoke`. El cliente se desconecta y no puede volver
  a conectarse hasta que se ponga una clave nueva. Los visitantes reciben 502 mientras tanto.

**Secreto de un usuario visitante.** `POST /domains/{nombre}/visitor-users/{usuario}/rotate`
devuelve el secreto nuevo una sola vez. Entréguelo a quien usa ese usuario.

**Cuenta de administrador.** Cree la nueva con `lipstick-server admin create`, compruebe que entra y
desactive la antigua con `lipstick-server admin disable -username NOMBRE`, que además cierra sus
sesiones.

**Clave de cifrado (`secret.key`). No hay procedimiento de rotación.** El servidor carga la clave y
la usa; no existe un comando que la cambie ni que vuelva a cifrar los datos con otra. Si necesita
cambiarla por sospecha de filtración, el único camino hoy es volver a crear las claves de dominio y
los secretos de visitantes, uno a uno, y después borrar la clave antigua. Esto es una brecha que
debemos cerrar: hasta entonces, trátela como permanente y protéjala como tal.

## Actualizar

1. **Respaldo manual** de la base (ver arriba). El servidor también hace una copia antes de las
   migraciones, pero no la confíe como única.
2. **Compruebe la configuración** con la versión nueva antes de parar nada:
   ```bash
   lipstick -c /etc/lipstick/config.yml -check
   ```
   Imprime `configuración válida` o el error. Las claves nuevas (por ejemplo `debug`,
   `visitor_idle_seconds`) tienen valor por defecto.
3. **Pare el servicio**, reemplace el binario y arranque.
4. **Migraciones.** Se aplican en orden, cada una en su propia transacción, y cada una queda
   registrada en `schema_migrations`. Si una falla, se revierte, el servidor se detiene y el log dice
   cuál falló. Restaure el respaldo y vuelva a la versión anterior.
5. **Compruebe** `/ready`, la conexión de sus clientes y el log (`migration N applied`).

**Clúster.** Actualice un servidor cada vez, y compruebe `/ready` y los clientes antes de seguir con
el siguiente. Las migraciones usan un bloqueo en la base, así que no se pisan entre servidores; pero
no hemos probado el funcionamiento mezclado de dos versiones distintas. Hasta que lo probemos,
evítelo.

**Volver atrás.** La migración 3 elimina la columna `password_hash`. La versión anterior no se ha
probado contra esa base: para volver atrás, restaure la copia previa.

## Revisión periódica

- **Cada día:** `/ready` y `/health` (ver que no hay razones), los clientes conectados
  (`lipstick_connected_clients` en `/metrics`), y los errores del log.
- **Cada semana:** la copia de la base y la comprobación de que se puede restaurar.
- **Cada trimestre:** la restauración completa en otra base, la renovación del certificado, y la
  revisión de cuentas de administrador.
