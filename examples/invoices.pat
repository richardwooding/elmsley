-- Records, lists, functions and error handling, without a stack.
-- Try: elmsley run examples/invoices.pat
--      elmsley run examples/invoices.pat total 0.15

on run
  notify "Total due: " & total(0.15)
  try
    notify "Average: " & average([])
  catch err
    notify "Could not average: " & err.message
  end try
end run

function invoices
  return [
    {id: 1, customer: "Ada", amount: 120, paid: true},
    {id: 2, customer: "Grace", amount: 80.5, paid: false},
    {id: 3, customer: "Edsger", amount: 300, paid: false},
  ]
end invoices

function total taxRate: number
  set sum to 0
  repeat for each inv in invoices()
    if not inv.paid then
      set sum to sum + inv.amount
    end if
  end repeat
  return round(sum * (1 + taxRate), 2)
end total

function average xs: list of number
  if xs is empty then
    throw "no values"
  end if
  set sum to 0
  repeat for each x in xs
    set sum to sum + x
  end repeat
  return sum / length(xs)
end average
