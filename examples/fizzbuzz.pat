-- Try: elmsley run examples/fizzbuzz.pat
--      elmsley run examples/fizzbuzz.pat fizzbuzz 15

on run
  send fizzbuzz with 30
end run

on fizzbuzz limit: number
  set n to 1
  repeat limit times
    notify label(n)
    set n to n + 1
  end repeat
end fizzbuzz

function label n: number
  if n mod 15 is 0 then
    return "FizzBuzz"
  else if n mod 3 is 0 then
    return "Fizz"
  else if n mod 5 is 0 then
    return "Buzz"
  end if
  return text(n)
end label
