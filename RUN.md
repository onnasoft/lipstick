# Cómo correr Lipstick

Lipstick tiene dos partes: el **servidor**, que recibe el tráfico público, y el **cliente**, que corre donde está tu servicio local.

## Requisitos

- Go instalado.
- PostgreSQL en `localhost:5432` con el usuario y la base de datos de `server/config.yml`.
- NATS no hace falta para una instancia única. Solo un cluster lo usa.

## 1. Servidor

Desde la raíz del repo:

```bash
./server-run
```

`server-run` es un enlace a `server/run.sh`. Ese script comprueba que PostgreSQL y NATS respondan, imprime cómo conectar el cliente con la clave incluida y después ejecuta `go run main.go -c config.yml` dentro de `server/`. También puedes ejecutar `./server/run.sh` directamente.

La clave aparece en la salida del script. Si el script se ejecuta en una terminal compartida o en un log, trátala como un secreto.

La primera vez se genera un certificado TLS autofirmado en `server/certs/`. El servidor escucha en:

| Puerto | Uso |
|--------|-----|
| 5050 | Público: aquí entran los visitantes y los clientes del túnel (`https://`). Los clientes llegan al host `proxy.tunnel_host` |
| 5051 | Admin API (`https://`, solo en `127.0.0.1`, para crear dominios) |

En `server/config.yml` pon `proxy.tunnel_host: localhost` para la prueba local. El dominio de los visitantes debe ser otro nombre: aquí usamos `app.test`.

Si el servidor no arranca, el mensaje indica qué falta: la configuración, un puerto ocupado o una base de datos o NATS sin responder.

### Crear tu cuenta de administrador

Antes de tocar la API necesitas una cuenta de administrador. Se crea una vez, en la máquina del servidor, desde la consola. Te pedirá la contraseña dos veces, sin mostrarla:

```bash
lipstick-server admin create -username jtorres
```

### Crear el dominio

Cada dominio necesita un registro con una clave que el cliente usará. Esa clave no es una cuenta de admin. Entra con tu cuenta y créala con la admin API. El `TOKEN` de abajo lo obtiene de `/login`; reemplaza la contraseña por la tuya:

```bash
TOKEN=$(curl -sk -X POST https://127.0.0.1:5051/login -H 'Content-Type: application/json' -d '{"username":"jtorres","password":"<tu contraseña>"}' | python3 -c 'import sys,json; print(json.load(sys.stdin)["token"])')
CLIENT_KEY=$(openssl rand -hex 24)
echo "$CLIENT_KEY" > client_key.txt   # guarda la clave del cliente

curl -sk -X POST https://127.0.0.1:5051/domains \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  --data "{\"name\":\"app.test\",\"apiKey\":\"$CLIENT_KEY\",\"allowMultipleConnections\":true}"
```

Para ver los dominios registrados: `curl -sk https://127.0.0.1:5051/domains -H "Authorization: Bearer $TOKEN"`. La respuesta no incluye la clave del cliente; la clave solo se puede escribir, no leer.

Para ver el consumo diario de un dominio entre dos fechas (formato `YYYY-MM-DD`): `curl -sk "https://127.0.0.1:5051/domains/app.test/traffic?from=2026-01-01&to=2026-12-31" -H "Authorization: Bearer $TOKEN"`. Está en la misma admin API, solo en local.

La admin API solo escucha en `127.0.0.1`, así que no es accesible desde otras máquinas. Usa `-k` porque el certificado es autofirmado.

`client_key.txt` contiene la clave del cliente. Ya está en `.gitignore`, así que no se sube al repo.

## 2. Cliente

El cliente corre en la máquina donde está el servicio que quieres exponer. Necesitas:

1. El servidor en marcha (paso 1).
2. El dominio creado y el archivo `client_key.txt` con su clave.
3. Tu servicio local escuchando en un puerto, por ejemplo `127.0.0.1:8082`.

En otra terminal, desde la raíz del repo:

```bash
go run ./client \
  -d app.test \
  -s https://localhost:5050 \
  -p 127.0.0.1:8082 \
  -k "$(cat client_key.txt)" \
  -ca server/certs/server.crt
```

`-ca` le dice al cliente qué certificado del servidor confiar. Sin él, el cliente rechaza el certificado autofirmado y muestra el error `server certificate could not be verified`. Si el servidor usa un certificado firmado por una CA pública, no necesitas `-ca`.

Si prefieres un binario, compílalo una vez y ejecútalo con los mismos flags:

```bash
go build -o lipstick-client ./client
./lipstick-client -d app.test -s https://localhost:5050 -p 127.0.0.1:8082 -k "$(cat client_key.txt)" -ca server/certs/server.crt
```

Para no escribir `-ca` cada vez, puedes poner en un YAML del cliente:

```yaml
ca_file: /ruta/absoluta/a/lipstick/server/certs/server.crt
```

Úsalo con `-c ruta/al/config.yml`. Copia `client/config.yml.example` como punto de partida. Los flags de la línea de comandos tienen prioridad sobre el archivo.

Salida esperada:

```
https://localhost:5050 [127.0.0.1:8082]
Presiona Ctrl+C para salir.
Connecting to https://localhost:5050
Connected to server at https://localhost:5050
```

Para desconectarlo, presiona `Ctrl+C`. Si el cliente se desconecta, intenta reconectarse cada 3 segundos.

Los flags:

| Flag | Qué es | Ejemplo |
|------|--------|---------|
| `-d` | Subdominio que atiende este cliente. Es el nombre que llega a los visitantes | `app.test` |
| `-s` | URL del túnel del servidor (su `proxy.tunnel_host` y puerto). Debe usar `https://` | `https://localhost:5050` |
| `-p` | Servicio local que quieres exponer, `host:puerto`. Puedes pasar varios separados por espacio | `127.0.0.1:8082` |
| `-k` | Clave del dominio, la que creaste con la admin API | contenido de `client_key.txt` |
| `-ca` | Archivo PEM del certificado del servidor, para confiar en un certificado autofirmado | `server/certs/server.crt` |

El dominio lo indica `-d`, no la URL de `-s`. La URL de `-s` es el host del túnel del servidor.

Si el cliente imprime `Connected to server at https://localhost:5050`, la conexión está activa. Si la clave es incorrecta, el servidor la rechaza, pero el cliente todavía dice `Connected` (punto 31 de `revision.md`); revisa el log del servidor para confirmar.

## 3. Probar el túnel

Antes de probar, levanta un servicio local en el puerto que pasaste a `-p`. Por ejemplo:

```bash
mkdir -p /tmp/demo && echo "hola desde mi servicio local" > /tmp/demo/archivo.txt
cd /tmp/demo && python3 -m http.server 8082 --bind 127.0.0.1
```

Luego, desde otra terminal, pide el archivo a través del servidor:

```bash
curl -sk --resolve app.test:5050:127.0.0.1 https://app.test:5050/archivo.txt
```

`-k` acepta el certificado autofirmado. Si devuelve `hola desde mi servicio local`, el túnel funciona.

## Problemas conocidos

- **Peticiones que fallan de forma intermitente:** si reiniciaste un cliente, el servidor puede conservar su registro anterior y enviarle peticiones (punto 16). Reinicia el servidor para limpiar los registros.
- **TLS obligatorio:** no hay modo sin TLS. El servidor exige `tls.certificate_path` y `tls.key_path`, y el cliente exige `https://` en `server_url`. El cliente siempre verifica el certificado del servidor; no existe opción para omitirlo.
- **Servicios locales sin TLS:** `-p` acepta un servicio local en texto plano, por ejemplo `127.0.0.1:8082`. El túnel hacia el servidor siempre va cifrado, pero el tráfico entre el cliente y tu servicio local no. Si necesitas TLS también ahí, indica un destino con `https://`.
