-- A pocket calculator. Every key is a button whose label says what it does,
-- and its click comes here. Three hidden text parts hold the state between
-- clicks: the pending number, the pending operator, and "fresh", which is
-- "yes" when the next digit starts a new number.

on openCard
  send clear
end openCard

on click
  set key to text(the target.label)
  if key is in ["0", "1", "2", "3", "4", "5", "6", "7", "8", "9"] then
    send digit with key
  else if key is "." then
    send point
  else if key is in ["+", "−", "×", "÷"] then
    send operator with key
  else if key is "=" then
    send equals
  else if key is "C" then
    send clear
  else if key is "±" then
    send show with -number(text "display")
  else if key is "%" then
    send show with number(text "display") / 100
  else
    pass
  end if
end click

on digit d
  if text(text "fresh") is "yes" or text(text "display") is "0" then
    set text "display" to d
  else
    set text "display" to text(text "display") & d
  end if
  set text "fresh" to "no"
end digit

on point
  if text(text "fresh") is "yes" then
    set text "display" to "0."
  else if not (text(text "display") contains ".") then
    set text "display" to text(text "display") & "."
  end if
  set text "fresh" to "no"
end point

-- An operator after a second number works out the sum so far first, so
-- 2 + 3 × 4 reads left to right, as on a pocket calculator.
on operator op
  if text(text "operator") is not "" and text(text "fresh") is "no" then
    send equals
  end if
  set text "pending" to text(text "display")
  set text "operator" to op
  set text "expression" to text(text "display") & " " & op
  set text "fresh" to "yes"
end operator

on equals
  set op to text(text "operator")
  if op is not "" then
    send work with op
  end if
end equals

on work op
  set a to number(text "pending")
  set b to number(text "display")
  set text "expression" to text(text "pending") & " " & op & " " & text(text "display") & " ="
  if op is "+" then
    send show with a + b
  else if op is "−" then
    send show with a - b
  else if op is "×" then
    send show with a * b
  else if b is 0 then
    send clear
    set text "expression" to "Can't divide by zero"
  else
    send show with a / b
  end if
  set text "operator" to ""
end work

on clear
  set text "display" to "0"
  set text "expression" to ""
  set text "pending" to ""
  set text "operator" to ""
  set text "fresh" to "yes"
end clear

-- show puts a result on the display, rounded to hide floating-point noise
-- (0.1 + 0.2 shows 0.3), and makes the next digit start a new number.
on show n
  set text "display" to text(round(n, 10))
  set text "fresh" to "yes"
end show
