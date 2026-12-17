# One sample of iDroid's processes: time nproc rssKB pssKB swapPssKB cpuTicks springboard app
U=$(id -u)
P=$(ps -u $U -o PID= 2>/dev/null)
n=0; f=""
for p in $P; do f="$f /proc/$p/smaps_rollup"; n=$((n+1)); done
m=$(cat $f 2>/dev/null | awk '/^Rss:/{r+=$2}/^Pss:/{p+=$2}/^SwapPss:/{s+=$2}END{print r+0,p+0,s+0}')
c=$(cat $(echo $f | sed 's#smaps_rollup#stat#g') 2>/dev/null | awk '{sub(/.*\) /,""); t+=$12+$13}END{print t+0}')
names=$(cat $(echo $f | sed 's/smaps_rollup/comm/g') 2>/dev/null)
sb=0; app=0
echo "$names" | grep -qx SpringBoard && sb=1
echo "$names" | grep -qx TestIosBuid && app=1
echo "$(date +%s.%N | cut -c1-14) $n $m $c $sb $app"
