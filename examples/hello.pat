-- Try: elmsley run examples/hello.pat

on run
  set name to ask "What's your name?"
  if name is empty then
    set name to "stranger"
  end if
  notify greeting(name)
  if confirm("Count to five?") then
    send countTo with 5
  end if
end run

on countTo n: number
  repeat for each i in range(n)
    notify i + 1
  end repeat
end countTo

function greeting name
  return "Hello, " & name & "!"
end greeting

function range n: number
  set xs to []
  set i to 0
  repeat while i < n
    append(xs, i)
    set i to i + 1
  end repeat
  return xs
end range
