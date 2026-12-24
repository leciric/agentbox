#!/bin/bash
# Picks up the fixed schedule where results.txt ends.
cd ~/bench; touch results.txt
while n=$(wc -l < results.txt); [ $n -lt $(wc -l < sched.txt) ]; do
  read v l < <(sed -n $((n+1))p sched.txt); ./run.sh $v $l busy plain >/dev/null 2>>err3.txt
  [ $(wc -l < results.txt) -gt $n ] || exit 1
done
