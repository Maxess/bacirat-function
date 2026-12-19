import json,sys
for d in sys.argv[1:]:
 f=d+'.'; s=[a for a in map(json.loads,open(f+'stats')) if a[1]][:25]; x=json.loads(open(f+'json').readlines()[-1]);print(d,len(s),*[round((s[-1][i]-s[0][i])*100/(s[-1][0]-s[0][0]),2) for i in (2,6)],max(a[3] for a in s),s[-1][10]-s[0][10],*[x[k] for k in 'connections audio video seqGaps drawReceipts chatReceipts pageReceipts errors zeroA zeroV'.split()])
