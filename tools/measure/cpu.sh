# pid name cpuTicks for each of iDroid's processes
for p in $(ps -u $(id -u) -o PID=); do
  n=$(cat /proc/$p/comm 2>/dev/null) || continue
  t=$(sed 's/.*) //' /proc/$p/stat 2>/dev/null | awk '{print $12+$13}') || continue
  echo "$p $n $t"
done
