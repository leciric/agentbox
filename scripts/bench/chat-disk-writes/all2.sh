cd ~/bench; mv results.txt results1.txt
for v in base ckpt pieces both; do ./run.sh $v mid idle trace; done
for i in 1 2; do for l in mixed text; do for v in both pieces ckpt base; do ./run.sh $v $l idle trace; done; done; done
for i in 1 2 3 4 5; do for l in mixed text; do for v in $(shuf -e base ckpt pieces both); do ./run.sh $v $l busy plain; done; done; done
