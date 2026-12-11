import argparse, json, subprocess, tempfile, threading, time, socket, urllib.request
from pathlib import Path
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

parser=argparse.ArgumentParser(); parser.add_argument('--binary',required=True); args=parser.parse_args()
configured=False
attempts=[]
class Center(BaseHTTPRequestHandler):
 def log_message(self,*args): pass
 def do_GET(self): self.handle_request()
 def do_POST(self): self.handle_request()
 def handle_request(self):
  global attempts
  body=json.loads(self.rfile.read(int(self.headers.get('Content-Length',0))) or b'null')
  data=None
  if self.path.endswith('/bindings/active'): data={'items':[{'id':9,'user_id':12,'device_fingerprint':'serial-test'}]}
  elif self.path.endswith('/work-sessions'): data={'items':[]}
  elif self.path.endswith('/events/batch'):
   event=body['events'][0]; attempts.append(event)
   assert event['binding_id']==9 and event['device_fingerprint']=='serial-test'
   data={'accepted_event_ids':[event['event_id']],'items':[{'event_id':event['event_id'],'outcome':'auto_started' if configured else 'default_operation_type_required','record_id':81 if configured else 0}]}
  elif self.path.endswith('/register'): data={'node':{'id':1}}
  elif self.path.endswith('/claim'): data={'job':None}
  self.send_response(200);self.send_header('Content-Type','application/json');self.end_headers();self.wfile.write(json.dumps({'code':0,'data':data,'msg':'ok'}).encode())
center=ThreadingHTTPServer(('127.0.0.1',0),Center)
threading.Thread(target=center.serve_forever,daemon=True).start()
with socket.socket() as sock: sock.bind(('127.0.0.1',0)); port=sock.getsockname()[1]
base=f'http://127.0.0.1:{port}'
def request(path,body=None,method=None):
 req=urllib.request.Request(base+path,data=json.dumps(body).encode() if body is not None else None,method=method,headers={'Content-Type':'application/json','X-Edge-Admin-Token':'local-test'})
 with urllib.request.urlopen(req,timeout=3) as response:return json.load(response)
def wait(fn):
 last=None
 for _ in range(150):
  try:
   last=fn()
   if last:return last
  except (OSError,ValueError):pass
  time.sleep(.1)
 raise AssertionError(f'condition timed out: {last}')
with tempfile.TemporaryDirectory(prefix='fscm-upload-') as temp:
 cfg=Path(temp)/'edge.yaml'
 cfg.write_text(f'database:\n  sqlite_path: "{Path(temp).as_posix()}/edge.db"\nserver:\n  port: "{port}"\nedge:\n  node_id: edge-smoke\n  namespace_id: 7\n  center_url: "http://127.0.0.1:{center.server_port}"\n  api_token: test-token\n  admin_token: local-test\n')
 with open(Path(temp)/'service.log','wb') as log:
  proc=subprocess.Popen([str(Path(args.binary).resolve()),'--config',str(cfg)],stdout=log,stderr=log,creationflags=subprocess.CREATE_NO_WINDOW)
  try:
   wait(lambda:request('/edge/health'))
   request('/edge/scanners/config',{'enabled':True},'PUT')
   request('/edge/scanners/devices',{'devices':[{'fingerprint':'serial-test','transport':'serial','state':'online','name':'Serial test'}]},'PUT')
   wait(lambda:request('/edge/scanners/status').get('bindings'))
   event={'capture_id':'smoke-capture','device_fingerprint':'serial-test','payload':'ORDER-123','scanned_at':'2026-11-17T00:00:00Z'}
   receipt=request('/edge/scanners/input',event,'POST'); assert receipt['outcome']=='queued',receipt
   wait(lambda:len(attempts)>0)
   result=request('/edge/scanners/results/smoke-capture');assert result['outcome']=='queued',result
   configured=True
   request('/edge/scanners/events/smoke-capture/retry',{},'POST')
   wait(lambda:request('/edge/scanners/results/smoke-capture')['outcome']=='uploaded')
   repeated=request('/edge/scanners/input',event,'POST');assert repeated['outcome']=='uploaded',repeated
   assert len(attempts)==2,attempts
   print(json.dumps({'result':'PASS','binary':str(Path(args.binary).resolve()),'attempts':len(attempts),'checks':['HTTP ingress','no-session queue','business rejection retained','retry after configuration recovery','center acknowledgement','duplicate capture idempotency']}))
  finally:proc.terminate();proc.wait(timeout=10)
center.shutdown()
