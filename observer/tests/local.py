"""Exercise disposable characters against the built server. Never use a shared world."""
import hashlib, contextlib, json, os, shutil, socket, sqlite3, subprocess, sys, tempfile, time, urllib.request
from pathlib import Path
ROOT=Path(__file__).resolve().parents[2]
BIN=Path(sys.argv[1]).resolve()

def port():
    with socket.socket() as s:
        s.bind(('127.0.0.1',0))
        return s.getsockname()[1]

@contextlib.contextmanager
def game(d,enabled=True,clock=True):
    www,tel=port(),port()
    url=f'http://127.0.0.1:{www}/observer/'
    args=[BIN/'server','-http-bind','127.0.0.1','-telnet-bind','127.0.0.1','-port',str(www),'-telnet-port',str(tel),'-whod-port','0','-db',str(d/'game.sqlite')]
    if enabled:args+=['-observer-grants',str(d/'grants')]
    env=dict(PATH=os.environ['PATH'],HOME=str(d),ENVIRONMENT='development',DP_SEED='42',DP_DRAW_LOG='1',DP_DRAW_LOG_FILE=str(d/'draws'),DP_FIXED_TIME='1780000000')
    if clock:env['DP_CLOCK']='1'
    with (d/'server.log').open('wb') as log:
        proc=subprocess.Popen(args,cwd=d,env=env,stdout=log,stderr=log)
        try:
            for _ in range(200):
                if proc.poll() is not None:raise RuntimeError((d/'server.log').read_text()[-1800:])
                try:
                    urllib.request.urlopen(f'http://127.0.0.1:{www}/health',timeout=.5).close()
                    break
                except OSError:time.sleep(.05)
            else:raise RuntimeError('startup timeout')
            yield tel,url
        finally:
            proc.terminate()
            try: proc.wait(timeout=10)
            except subprocess.TimeoutExpired:proc.kill();proc.wait()
            log.flush()
            contents=(d/'server.log').read_text(errors='replace')
            if 'WARNING: DATA RACE' in contents:
                print(contents.split('WARNING: DATA RACE',1)[1][:2500],file=sys.stderr)
                raise AssertionError("race detected in disposable server")

def grant(d,players='Wren:2'):
    return subprocess.check_output([BIN/'grant','-dir',d/'grants','-players',players,'-history','-export'],text=True,stderr=subprocess.DEVNULL).strip()

def api(url,token,path):
    return json.load(urllib.request.urlopen(urllib.request.Request(url+path,headers={'Authorization':'Bearer '+token}),timeout=4))

def drain(s,wait=.08):
    s.settimeout(wait)
    out=b''
    while True:
        try:b=s.recv(65536)
        except socket.timeout:break
        if not b:break
        out+=b
        s.settimeout(.045)
    return out

def create(tel,name):
    s=socket.create_connection(('127.0.0.1',tel))
    drain(s,1)
    for x in [name,'y','testpass42','testpass42','N','M','H','W','K','Y','','1']:
        s.sendall((x+'\r\n').encode())
        out=drain(s,1)
        assert out, name
    return s

def setup(d):
    shutil.copytree(ROOT/'lib',d/'lib')
    (d/'grants').mkdir(mode=0o700)

def sample(enabled):
    with tempfile.TemporaryDirectory() as tmp:
        d=Path(tmp)
        setup(d)
        token=grant(d)
        with game(d,enabled) as (tel,url):
            with create(tel,'Vigil') as god, create(tel,'Wren') as s:
                assert sqlite3.connect(d/'game.sqlite').execute('select id,name,level from players order by id').fetchall()==[(1,'Vigil',40),(2,'Wren',1)]
                # Complete the newbie entry before beginning the measured interval.
                s.sendall(b'look\r\n')
                drain(s,1)
                if enabled:
                    r=api(url,token,'roster')
                    assert len(r['Sessions'])==1
                    session=r['Sessions'][0]
                transcript=b''
                start=time.monotonic()
                for x in ['inventory','equipment','abilities','score','look','wimpy','wear all','kill phantom','flee']:
                    s.sendall((x+'\r\n').encode())
                    out=drain(s,1)
                    assert out.endswith(b'> '),out
                    transcript+=out
                    time.sleep(.066)
                elapsed=time.monotonic()-start
                if enabled:
                    s.sendall(b'tell Vigil sentinelPrivate\r\n')
                    drain(s,1)
                    god.sendall(b'tell Wren sentinelIncoming\r\n')
                    drain(god,1)
                    drain(s,.25)
                    page=api(url,token,'history?id='+session['ID']+'&after='+str(session['Last']))
                    for forbidden in ['sentinel','testpass42','password','Did I get that right']:
                        assert forbidden.lower() not in json.dumps(page).lower()
                    events=page['Events']
                    assert [e['ID'] for e in events]==list(range(session['Last']+1,session['Last']+1+len(events)))
                    prompts=[i for i,e in enumerate(events) if e['Kind']=='prompt']
                    observed=''.join(e['Text'] for e in events[:prompts[8]+1] if e['Kind'] in ('output','prompt')).encode()
                    assert observed==transcript,(observed,transcript)
                    before,after=events[prompts[0]]['State'],events[prompts[-1]]['State']
                    assert len(before['Inventory'])==3 and not before['Equipment'] and len(before['Abilities'])==6
                    assert len(after['Equipment'])==3 and not after['Inventory']
                    assert before['Vitals']['Move']>after['Vitals']['Move']
                    print('Matched 9 commands with prompts and snapshots, sensitive text absent.')
                else:
                    s.sendall(b'tell Vigil sentinelPrivate\r\n')
                    drain(s,1)
                    god.sendall(b'tell Wren sentinelIncoming\r\n')
                    drain(god,1)
                    drain(s,.25)
                draws=(d/'draws').read_bytes()
                for data in (transcript,draws):
                    print('enabled',enabled,'bytes',len(data),'lines',data.count(b'\n'),'sha256',hashlib.sha256(data).hexdigest())
                print('script seconds',elapsed)
                return transcript,draws

def navigation(enabled):
    """Match visible navigation text, without revealing adjacent private text."""
    with tempfile.TemporaryDirectory() as tmp:
        d = Path(tmp)
        setup(d)
        token = grant(d)
        with game(d, enabled) as (tel, url):
            with create(tel, 'Vigil') as god, create(tel, 'Wren') as s:
                s.sendall(b'look\r\n')
                drain(s, 1)
                if enabled:
                    session, = api(url, token, 'roster')['Sessions']
                    cursor = session['Last']
                transcript = []
                for cmd in ('exit', 'look north', 'north', 'exits', 'look east'):
                    s.sendall(cmd.encode() + b'\r\n')
                    raw = drain(s, 1)
                    assert b'Western Vestibule' in raw or b'At the Temple Altar' in raw, raw
                    transcript.append(raw)
                    if enabled:
                        events = api(url, token, f"history?id={session['ID']}&after={cursor}")['Events']
                        cursor = events[-1]['ID']
                        assert [(e['Kind'],e['Text']) for e in events if e['Kind'] in ('received','executed')] == [('received',cmd), ('executed',cmd)]
                        observed = ''.join(e['Text'] for e in events if e['Kind'] in ('output','prompt')).encode()
                        assert observed == raw, (cmd, observed, raw)
                        assert events[-1]['State']['Room'] == ('Temple Infirmary' if cmd in ('exit','look north') else 'Western Vestibule')
                god.sendall(b'tell Wren PrivateNavigationSentinel\r\n')
                drain(god, 1)
                assert b'PrivateNavigationSentinel' in drain(s, 1)
                if enabled:
                    events = api(url, token, f"history?id={session['ID']}&after={cursor}")['Events']
                    assert any(e['Kind']=='omitted' for e in events)
                    assert 'PrivateNavigationSentinel' not in json.dumps(events)
                return transcript, (d/'draws').read_bytes()

if __name__=='__main__':
    assert sample(False)==sample(True)
    print('PASS seed 42, identical player bytes and draw logs')
    assert navigation(False) == navigation(True)
    print('PASS exit, exits and directional look match telnet, room, privacy and draw logs')
