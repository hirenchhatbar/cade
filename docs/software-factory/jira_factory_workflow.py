from diagrams import Cluster, Diagram, Edge
from diagrams.programming.flowchart import Action, Decision, StartEnd

CLAUDE = "royalblue"
DEV = "darkgreen"
PM = "darkorange"
BLOCK = "firebrick"

with Diagram(
    "Build Workflow: Story, Task, Bug",
    filename="jira_factory_workflow",
    outformat="png",
    show=False,
    direction="TB",
    graph_attr={"splines": "spline", "nodesep": "1.0", "ranksep": "0.9", "fontsize": "28", "pad": "0.5"},
    edge_attr={"fontsize": "12"},
):
    start = StartEnd("New ticket\n(assignee: Claude)")

    with Cluster("TODO column"):
        todo = Action("To Do")
        plan_review = Action("Plan Review")
        plan_ok = Decision("Plan\napproved?")
        ready = Action("Ready for Dev")

    in_progress = Action("In Progress")
    dev_review = Action("Developer Review")
    pr_ok = Decision("PR\napproved?")
    qat = Action("QAT")
    qa_ok = Decision("QA\nresult?")
    done = StartEnd("Done")
    new_ticket = StartEnd("New ticket\nfor the extra scope")
    blocked = Action("Blocked")

    start >> todo
    todo >> Edge(label="Claude posts plan\nassign: dev", color=CLAUDE) >> plan_review
    plan_review >> Edge(label="dev reviews", color=DEV) >> plan_ok
    plan_ok >> Edge(label="no: comment\nassign: Claude", color=DEV, style="dashed") >> todo
    plan_ok >> Edge(label="yes (dev only)\nassign: Claude", color=DEV) >> ready
    ready >> Edge(label="Claude starts", color=CLAUDE) >> in_progress
    in_progress >> Edge(label="Claude raises PR\nassign: dev", color=CLAUDE) >> dev_review
    dev_review >> Edge(label="dev reviews", color=DEV) >> pr_ok
    pr_ok >> Edge(label="no: changes\nassign: Claude", color=DEV, style="dashed") >> in_progress
    pr_ok >> Edge(label="yes: merge\nassign: PM", color=DEV) >> qat
    pr_ok >> Edge(label="yes, Task with no\nuser-facing change: merge", color=DEV, style="bold") >> done
    qat >> Edge(label="PM tests", color=PM) >> qa_ok
    qa_ok >> Edge(label="bug: fix\nassign: Claude", color=PM, style="dashed") >> in_progress
    qa_ok >> Edge(label="plan wrong: replan\nassign: Claude", color=PM, style="dashed") >> todo
    qa_ok >> Edge(label="passes", color=PM) >> done
    qa_ok >> Edge(label="new requirement:\nPM creates ticket", color=PM, style="dashed") >> new_ticket
    new_ticket >> Edge(label="current ticket", color=PM) >> done

    for s in (todo, ready, in_progress):
        s >> Edge(label="question", color=BLOCK, style="dotted") >> blocked
    blocked >> Edge(label="answered,\nno plan yet", color=BLOCK, style="dotted") >> todo
    blocked >> Edge(label="answered,\nplan approved", color=BLOCK, style="dotted") >> ready

with Diagram(
    "Investigation Workflow: Spike",
    filename="jira_investigation_workflow",
    outformat="png",
    show=False,
    direction="TB",
    graph_attr={"splines": "spline", "nodesep": "1.0", "ranksep": "0.9", "fontsize": "28", "pad": "0.5"},
    edge_attr={"fontsize": "12"},
):
    start = StartEnd("New Spike\n(assignee: Claude)")
    todo = Action("To Do")
    in_progress = Action("In Progress")
    dev_review = Action("Developer Review")
    ok = Decision("Findings\naccepted?")
    follow_up = StartEnd("Follow-up Story /\nTask / Bug tickets")
    done = StartEnd("Done")
    blocked = Action("Blocked")

    start >> todo
    todo >> Edge(label="Claude starts\n(no plan step)", color=CLAUDE) >> in_progress
    in_progress >> Edge(label="Claude posts findings\n+ recommendation\nassign: dev", color=CLAUDE) >> dev_review
    dev_review >> Edge(label="dev reviews", color=DEV) >> ok
    ok >> Edge(label="no: questions\nassign: Claude", color=DEV, style="dashed") >> in_progress
    ok >> Edge(label="yes: dev creates", color=DEV) >> follow_up
    ok >> Edge(label="yes", color=DEV) >> done
    in_progress >> Edge(label="question", color=BLOCK, style="dotted") >> blocked
    blocked >> Edge(label="answered", color=BLOCK, style="dotted") >> in_progress
