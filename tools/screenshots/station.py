# station.py MP3 TITLE NAME [PORT] – a tiny Icecast-like test station for
# the radio screenshots: loops one MP3 on http://127.0.0.1:PORT/ and sends
# NAME as icy-name and TITLE as ICY StreamTitle, so the player shows a
# station name and a song title without depending on a real station.
import http.server
import socketserver
import sys
import time

MP3, TITLE, NAME = sys.argv[1], sys.argv[2], sys.argv[3]
PORT = int(sys.argv[4]) if len(sys.argv) > 4 else 8123
META = 8192  # bytes of audio between two metadata blocks
data = open(MP3, 'rb').read()


def meta_block():
    s = ("StreamTitle='%s';" % TITLE).encode()
    n = (len(s) + 15) // 16
    return bytes([n]) + s.ljust(n * 16, b'\0')


class H(http.server.BaseHTTPRequestHandler):
    protocol_version = 'HTTP/1.0'

    def do_GET(self):
        self.send_response(200)
        self.send_header('Content-Type', 'audio/mpeg')
        self.send_header('icy-name', NAME)
        self.send_header('icy-br', '32')
        want = self.headers.get('Icy-MetaData') == '1'
        if want:
            self.send_header('icy-metaint', str(META))
        self.end_headers()
        pos = 0
        sent = 0
        try:
            while True:
                chunk = data[pos:pos + 4096]
                if not chunk:
                    pos = 0
                    continue
                pos += len(chunk)
                while chunk:
                    room = META - sent if want else len(chunk)
                    part, chunk = chunk[:room], chunk[room:]
                    self.wfile.write(part)
                    sent += len(part)
                    if want and sent == META:
                        self.wfile.write(meta_block())
                        sent = 0
                # 4 KB per 0.5 s = 64 kbit/s: faster than the 32 kbit/s
                # songs, so the player's buffer fills, but not at once.
                time.sleep(0.5)
        except (BrokenPipeError, ConnectionResetError):
            pass

    def log_message(self, *a):
        pass


class S(socketserver.ThreadingMixIn, http.server.HTTPServer):
    daemon_threads = True


S(('127.0.0.1', PORT), H).serve_forever()
