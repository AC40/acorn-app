"""Lists the functions of a `sample` file by the time spent in them, below one root function:
    sample-tree.py <file> <root symbol> <how many> [only this library]
The root "*" is all the main thread did (its waiting is left out)."""
import re,sys
from collections import defaultdict
f,root=sys.argv[1],sys.argv[2]; top=int(sys.argv[3]); flt=sys.argv[4] if len(sys.argv)>4 else ''
R=re.compile(r'^([ +!:|]*)(\d+) (.*?)  \(in ([^)]*)\)')
inc=defaultdict(int); selfc=defaultdict(int); stack=[]; names=defaultdict(int); total=0; inside=0
everything=root=='*'; threads=0; idle='mach_msg'
if everything: inside=1
def pop():
    global inside
    d,n,key,isroot,kids,c,counted=stack.pop()
    if inside: selfc[key]+=c-kids
    names[n]-=1
    if isroot: inside-=1
for l in open(f,errors='replace'):
    if l.startswith('Total number in stack'): break
    if everything and re.match(r'^ +\d+ Thread_',l):
        threads+=1
        if threads>1: break
        continue
    m=R.match(l)
    if not m: continue
    d,c,n,lib=len(m.group(1)),int(m.group(2)),m.group(3)[:170],m.group(4)
    while stack and stack[-1][0]>=d: pop()
    if stack: stack[-1][4]+=c
    key=(n,lib); isroot=not everything and root in n
    if isroot and not inside: total+=c
    if inside and not names[n]: inc[key]+=c
    if isroot: inside+=1
    names[n]+=1
    stack.append([d,n,key,isroot,0,c,0])
while stack: pop()
if everything: total=sum(selfc.values())-sum(v for k,v in selfc.items() if idle in k[0])
print('TOTAL',total)
for k,v in [x for x in sorted(inc.items(),key=lambda x:-x[1]) if not flt or flt in x[0][1]][:top]: print(v,k[1],k[0])
print('--self')
for k,v in sorted(selfc.items(),key=lambda x:-x[1])[:25]: print(v,k[1],k[0])
