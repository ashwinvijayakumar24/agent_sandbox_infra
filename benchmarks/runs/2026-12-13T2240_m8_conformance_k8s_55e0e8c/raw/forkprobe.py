import os, sys, time
n = int(sys.argv[1]); t = time.time(); k = 0
try:
    while k < n:
        if os.fork() == 0:
            os.execv('/bin/sleep', ['sleep', '20'])
        k += 1
        if k % 100 == 0: print(k, round(time.time()-t, 2), flush=True)
    print('done', k, round(time.time()-t, 2), flush=True)
except OSError as e:
    print('blocked', k, e, round(time.time()-t, 2), flush=True)
